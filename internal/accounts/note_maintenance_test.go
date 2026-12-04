package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const maintenanceOwner = "00000000-0000-4000-8000-000000000001"

func vaultFixture(t *testing.T) (string, string) {
	t.Helper()
	vault := t.TempDir()
	dir := filepath.Join(vault, "Daily", "Trades")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "261017-NVDA.md")
	if err := os.WriteFile(file, []byte("---\n品种/ticker: NVDA\n方向/direction: 多\n入场/entry_price: 100\n---\n\nOriginal observation\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return vault, file
}
func TestSyncDryRunHasNoCloudReadsOrWritesWithConfiguredOwner(t *testing.T) {
	vault, _ := vaultFixture(t)
	os.WriteFile(filepath.Join(vault, "Daily", "Trades", "no-frontmatter.md"), []byte("no frontmatter"), 0600)
	os.WriteFile(filepath.Join(vault, "Daily", "Trades", "bad.md"), []byte("---\nticker: ???\n---\ninvalid"), 0600)
	s, _ := fixture(map[string]string{"VAULT_DIR": vault, "OWNER_USER_ID": maintenanceOwner}, func(*http.Request) (*http.Response, error) { t.Fatal("dry run contacted cloud"); return nil, nil })
	var out bytes.Buffer
	result, err := s.SyncObsidian(context.Background(), NoteSyncOptions{DryRun: true}, &out)
	if err != nil || result.Scanned != 3 || result.Written != 1 || result.Skipped != 2 || result.Unchanged != 0 {
		t.Fatal(result, err)
	}
	if !strings.Contains(out.String(), "WOULD WRITE notes/"+maintenanceOwner+"/2026-10-17_NVDA_") {
		t.Fatal(out.String())
	}
}
func TestSyncStableSourceKeyHashAndUnchangedSkip(t *testing.T) {
	vault, file := vaultFixture(t)
	env := sbEnv()
	env["VAULT_DIR"] = vault
	env["OWNER_USER_ID"] = maintenanceOwner
	env["R2_ACCOUNT_ID"] = "test-account"
	env["R2_ACCESS_KEY_ID"] = "test-id"
	env["R2_SECRET_ACCESS_KEY"] = "test-secret"
	key, hash := "", ""
	puts, upserts := 0, 0
	order := []string{}
	s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Host, "r2.cloudflarestorage.com") {
			if r.Method != "PUT" {
				t.Fatal("unexpected object operation")
			}
			puts++
			order = append(order, "object")
			if key != "" && r.URL.Path != "/trade-notes/"+key {
				t.Fatal("edit changed stable object key")
			}
			return response(200, nil), nil
		}
		if r.Method == "GET" {
			if r.URL.Query().Get("user_id") != "eq."+maintenanceOwner || r.URL.Query().Get("source") != "eq.obsidian_sync" {
				t.Fatal("unscoped existing-note lookup")
			}
			rows := []any{}
			if key != "" {
				rows = append(rows, map[string]any{"r2_key": key, "body_hash": hash})
			}
			return response(200, rows), nil
		}
		upserts++
		order = append(order, "index")
		var row map[string]any
		json.NewDecoder(r.Body).Decode(&row)
		if row["source"] != "obsidian_sync" || row["symbol_base"] != "NVDA" || row["note_date"] != "2026-10-17" {
			t.Fatal(row)
		}
		newKey := row["r2_key"].(string)
		if key != "" && newKey != key {
			t.Fatal("key drift")
		}
		key = newKey
		hash = row["body_hash"].(string)
		return response(200, []any{row}), nil
	})
	first, e := s.SyncObsidian(context.Background(), NoteSyncOptions{}, io.Discard)
	if e != nil || first.Written != 1 {
		t.Fatal(first, e)
	}
	second, e := s.SyncObsidian(context.Background(), NoteSyncOptions{}, io.Discard)
	if e != nil || second.Unchanged != 1 || puts != 1 || upserts != 1 {
		t.Fatal(second, e, puts, upserts)
	}
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile(file, append(data, []byte("New detail\n")...), 0600)
	previousHash := hash
	third, e := s.SyncObsidian(context.Background(), NoteSyncOptions{}, io.Discard)
	if e != nil || third.Written != 1 || puts != 2 || upserts != 2 || hash == previousHash || strings.Join(order, ",") != "object,index,object,index" {
		t.Fatal(third, e, puts, upserts, order)
	}
}
func TestRebuildUsesCanonicalObjectBytesAndNeverRewritesR2(t *testing.T) {
	for _, dry := range []bool{false, true} {
		t.Run(map[bool]string{false: "write-index", true: "dry-run"}[dry], func(t *testing.T) {
			env := sbEnv()
			env["R2_ACCOUNT_ID"] = "test-account"
			env["R2_ACCESS_KEY_ID"] = "test-id"
			env["R2_SECRET_ACCESS_KEY"] = "test-secret"
			key := "notes/" + maintenanceOwner + "/source.md"
			note, _ := renderNote(maintenanceOwner, map[string]any{"symbol": "NVDA", "date": "2026-10-17", "source": "obsidian_sync"}, "source body", "")
			md := note.md + "\n\n"
			upserts := 0
			lists := 0
			s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "database.example" {
					if r.Method != "POST" || r.URL.Path != "/rest/v1/trade_notes" {
						t.Fatal("unexpected database operation")
					}
					upserts++
					var row map[string]any
					json.NewDecoder(r.Body).Decode(&row)
					if row["body_hash"] != sha(md) || row["r2_key"] != key || row["user_id"] != maintenanceOwner {
						t.Fatal("rebuild changed source identity")
					}
					return response(200, []any{row}), nil
				}
				if r.Method != "GET" {
					t.Fatal("rebuild mutated canonical storage")
				}
				if r.URL.Path == "/trade-notes" {
					lists++
					if r.URL.Query().Get("prefix") != "notes/" {
						t.Fatal("wrong prefix")
					}
					xml := "<ListBucketResult><Contents><Key>" + key + "</Key></Contents><NextContinuationToken>page-two</NextContinuationToken></ListBucketResult>"
					if r.URL.Query().Get("continuation-token") == "page-two" {
						xml = "<ListBucketResult><Contents><Key>unexpected/key.md</Key></Contents><Contents><Key>notes/" + maintenanceOwner + "/no-frontmatter.md</Key></Contents></ListBucketResult>"
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(xml))}, nil
				}
				body := md
				if strings.HasSuffix(r.URL.Path, "no-frontmatter.md") {
					body = "invalid"
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			result, e := s.RebuildNotes(context.Background(), dry, io.Discard)
			want := 1
			if dry {
				want = 0
			}
			if e != nil || result.Upserted != 1 || result.Failed != 2 || upserts != want || lists != 2 {
				t.Fatal(result, e, upserts, lists)
			}
		})
	}
}
func TestOwnerEmailLookupRequiresExactMatch(t *testing.T) {
	s, _ := fixture(map[string]string{"OWNER_EMAIL": "owner@example.com", "SUPABASE_URL": "https://database.example", "SUPABASE_SERVICE_ROLE_KEY": "test-key"}, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/auth/v1/admin/users" || r.URL.Query().Get("email") != "owner@example.com" {
			t.Fatal(r.URL)
		}
		return response(200, map[string]any{"users": []any{map[string]any{"id": "wrong", "email": "other@example.com"}, map[string]any{"id": maintenanceOwner, "email": "owner@example.com"}}}), nil
	})
	id, e := s.resolveOwnerID(context.Background())
	if e != nil || id != maintenanceOwner {
		t.Fatal(id, e)
	}
}

func TestNoteWalkPreservesDirectoryErrors(t *testing.T) {
	root := filepath.Join("vault", "Daily", "Trades")
	visited := false
	visitor := noteFileVisitor(context.Background(), root, func(string) error { visited = true; return nil })
	permission := &fs.PathError{Op: "readdir", Path: root, Err: fs.ErrPermission}
	if err := visitor(root, nil, permission); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("permission failure swallowed: %v", err)
	}
	missing := &fs.PathError{Op: "lstat", Path: root, Err: fs.ErrNotExist}
	if err := visitor(root, nil, missing); err != nil {
		t.Fatalf("optional missing root rejected: %v", err)
	}
	nested := filepath.Join(root, "nested")
	if err := visitor(nested, nil, &fs.PathError{Op: "lstat", Path: nested, Err: fs.ErrNotExist}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("nested error swallowed: %v", err)
	}
	if visited {
		t.Fatal("filesystem errors reached note processing")
	}
}
func TestSyncInvalidVaultIsNotReportedAsSuccessfulEmptySync(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("not a vault"), 0600); err != nil {
		t.Fatal(err)
	}
	service, _ := fixture(map[string]string{"VAULT_DIR": file, "OWNER_USER_ID": maintenanceOwner}, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected cloud call"); return nil, nil })
	var out bytes.Buffer
	if _, err := service.SyncObsidian(context.Background(), NoteSyncOptions{DryRun: true}, &out); err == nil {
		t.Fatal("invalid configured vault returned success")
	}
	if strings.Contains(out.String(), "Done:") {
		t.Fatal("failure printed success summary")
	}
}
