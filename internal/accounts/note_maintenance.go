package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type NoteSyncOptions struct{ DryRun bool }
type NoteSyncResult struct{ Scanned, Written, Unchanged, Skipped int }
type NoteRebuildResult struct{ Upserted, Failed int }

// resolveOwnerID returns OWNER_USER_ID, else the Supabase user id for OWNER_EMAIL, cached for the process lifetime once found.
func (s *Service) resolveOwnerID(ctx context.Context) (string, error) {
	if id := s.app.Get("OWNER_USER_ID", ""); id != "" {
		return id, nil
	}
	s.mu.Lock()
	id := s.ownerID
	s.mu.Unlock()
	if id != "" {
		return id, nil
	}
	id, err := s.lookupOwnerByEmail(ctx)
	if err == nil {
		s.mu.Lock()
		s.ownerID = id
		s.mu.Unlock()
	}
	return id, err
}

func (s *Service) lookupOwnerByEmail(ctx context.Context) (string, error) {
	email := strings.TrimSpace(s.app.Get("OWNER_EMAIL", ""))
	if email == "" {
		return "", errors.New("set OWNER_USER_ID or OWNER_EMAIL")
	}
	target := strings.TrimRight(s.app.Get("SUPABASE_URL", ""), "/") + "/auth/v1/admin/users?" + query(map[string]string{"email": email})
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return "", err
	}
	for k, v := range s.sbHeaders() {
		req.Header.Set(k, v)
	}
	response, err := s.app.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return "", fmt.Errorf("Supabase admin users lookup: %d", response.StatusCode)
	}
	var raw any
	if err = json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&raw); err != nil {
		return "", err
	}
	rows, ok := raw.([]any)
	if !ok {
		if object, yes := raw.(map[string]any); yes {
			rows, _ = object["users"].([]any)
		}
	}
	for _, item := range rows {
		user, ok := item.(map[string]any)
		if email2, _ := user["email"].(string); ok && strings.EqualFold(email2, email) {
			if id, yes := user["id"].(string); yes && id != "" {
				return id, nil
			}
		}
	}
	return "", errors.New("no Supabase user found for configured owner email")
}

// SyncObsidian shares the API's canonical bytes and R2-first write sequence.
// Sync is disabled when VAULT_DIR is unset. DryRun reads local notes only when OWNER_USER_ID is already configured.
func (s *Service) SyncObsidian(ctx context.Context, opts NoteSyncOptions, out io.Writer) (NoteSyncResult, error) {
	result := NoteSyncResult{}
	vault := strings.TrimSpace(s.app.Get("VAULT_DIR", ""))
	if vault == "" {
		if out != nil {
			fmt.Fprintln(out, "Vault sync disabled: set VAULT_DIR to enable it.")
		}
		return result, nil
	}
	if out == nil {
		out = io.Discard
	}
	owner, err := s.resolveOwnerID(ctx)
	if err != nil {
		return result, err
	}
	suffix := ""
	if opts.DryRun {
		suffix = " (dry run)"
	}
	fmt.Fprintf(out, "Syncing vault → cloud for owner %s%s\n", owner, suffix)
	existing := map[string]string{}
	if !opts.DryRun {
		value, err := s.sb(ctx, "GET", "trade_notes?"+query(map[string]string{"user_id": "eq." + owner, "source": "eq.obsidian_sync", "select": "r2_key,body_hash", "limit": "100000"}), nil, "")
		if err != nil {
			return result, err
		}
		if rows, ok := value.([]any); ok {
			for _, item := range rows {
				row, _ := item.(map[string]any)
				key, _ := row["r2_key"].(string)
				hash, _ := row["body_hash"].(string)
				existing[key] = hash
			}
		}
	}
	const legacyQuantDir = "Categories 分类/Quant"
	for _, dir := range []string{"Daily/Trades", legacyQuantDir} {
		root := filepath.Join(vault, filepath.FromSlash(dir))
		err = filepath.WalkDir(root, noteFileVisitor(ctx, root, func(file string) error {
			result.Scanned++
			if result.Scanned%50 == 0 {
				fmt.Fprintf(out, "  ...%d files scanned\n", result.Scanned)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				result.Skipped++
				return nil
			}
			fm, body, ok := parseMD(string(data))
			if !ok {
				result.Skipped++
				return nil
			}
			date := normDate(filenameDate.FindString(filepath.Base(file)))
			candidate := mapFrontmatter(fm, date)
			candidate["source"] = "obsidian_sync"
			rel, err := filepath.Rel(vault, file)
			if err != nil {
				return err
			}
			note, err := renderNote(owner, candidate, body, sha(rel))
			if err != nil {
				fmt.Fprintf(out, "  SKIP %s: %s\n", rel, err)
				result.Skipped++
				return nil
			}
			if existing[note.key] == note.hash {
				result.Unchanged++
				return nil
			}
			if opts.DryRun {
				fmt.Fprintf(out, "  WOULD WRITE %s\n", note.key)
				result.Written++
				return nil
			}
			if _, err = s.storeRendered(ctx, owner, note); err != nil {
				fmt.Fprintf(out, "  FAIL %s: %s\n", note.key, err)
				result.Skipped++
				return nil
			}
			result.Written++
			return nil
		}))
		if err != nil {
			return result, err
		}
	}
	fmt.Fprintf(out, "Done: %d scanned, %d written, %d unchanged, %d skipped/no-frontmatter\n", result.Scanned, result.Written, result.Unchanged, result.Skipped)
	return result, nil
}

func noteFileVisitor(ctx context.Context, root string, visit func(string) error) fs.WalkDirFunc {
	return func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == root && errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read note directory %s: %w", path, walkErr)
		}
		if entry.IsDir() || !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".md") {
			return nil
		}
		return visit(path)
	}
}

// RebuildNotes reconstructs only the index; canonical R2 objects are never rewritten.
func (s *Service) RebuildNotes(ctx context.Context, dryRun bool, out io.Writer) (NoteRebuildResult, error) {
	result := NoteRebuildResult{}
	if out == nil {
		out = io.Discard
	}
	if !s.r2Enabled() {
		return result, errors.New("R2 env vars not configured")
	}
	keys, err := s.r2List(ctx, "notes/")
	if err != nil {
		return result, err
	}
	fmt.Fprintf(out, "Rebuilding index from %d R2 objects\n", len(keys))
	for _, key := range keys {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		parts := strings.Split(key, "/")
		if len(parts) < 3 || parts[0] != "notes" || !idRE.MatchString(parts[1]) {
			fmt.Fprintf(out, "  SKIP unrecognized key: %s\n", key)
			result.Failed++
			continue
		}
		uid := parts[1]
		md, found, err := s.r2Get(ctx, key)
		if err != nil {
			fmt.Fprintf(out, "  FAIL %s: %s\n", key, err)
			result.Failed++
			continue
		}
		if !found {
			result.Failed++
			continue
		}
		fm, _, ok := parseMD(md)
		if !ok {
			fmt.Fprintf(out, "  SKIP no frontmatter: %s\n", key)
			result.Failed++
			continue
		}
		if str(fm["symbol_raw"]) == "" {
			fm["symbol_raw"] = fm["symbol"]
		}
		fields, err := validateNote(fm)
		if err != nil {
			fmt.Fprintf(out, "  SKIP %s: %s\n", key, err)
			result.Failed++
			continue
		}
		if dryRun {
			fmt.Fprintf(out, "  WOULD UPSERT %s\n", key)
		} else if _, err = s.upsertNoteIndex(ctx, uid, fields, key, sha(md)); err != nil {
			fmt.Fprintf(out, "  FAIL %s: %s\n", key, err)
			result.Failed++
			continue
		}
		result.Upserted++
		if result.Upserted%100 == 0 {
			fmt.Fprintf(out, "  ...%d rows upserted\n", result.Upserted)
		}
	}
	fmt.Fprintf(out, "Done: %d upserted, %d skipped/failed\n", result.Upserted, result.Failed)
	return result, nil
}
