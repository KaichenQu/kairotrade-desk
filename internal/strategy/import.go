package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"kairotrade/internal/core"
)

// ImportFunc is supplied by the application to avoid an importer/engine cycle.
// Definitions and problems must come from the deterministic importer contract.
type ImportFunc func(context.Context, string) (ImportResult, error)
type ImportResult struct {
	Definition Definition
	Problems   []ImportProblem
}
type ImportProblem struct {
	Kind      string
	Construct string
	Line      int
	ZH        string
	EN        string
}

func (s *Service) SetImporter(fn ImportFunc) { s.importScript = fn }
func (s *Service) canImport(user core.User) bool {
	return s.siteOwner(user) && s.app.Get("ANTHROPIC_API_KEY", "") != ""
}

const importDeadline = 95 * time.Second
const importStoreMargin = 15 * time.Second
const importAttempts = 8

const importLeaseKey = "public:strategies:import:v1"
const importLeaseTTL = importDeadline + importStoreMargin + time.Second

type importRequest struct {
	Lang   string `json:"lang"`
	Script string `json:"script"`
	Source struct {
		URL     string `json:"url"`
		Commit  string `json:"commit"`
		Path    string `json:"path"`
		Author  string `json:"author"`
		License string `json:"license"`
	} `json:"source"`
}

func (s *Service) importDefinition(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), importDeadline)
	defer cancel()
	r = r.WithContext(ctx)
	controller := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	defer controller.SetReadDeadline(time.Time{})
	defer controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Cache-Control", "private, no-store")
	outcome, stage, savedID := "rejected", "validate", ""
	started := time.Now()
	defer func() {
		attrs := []any{"outcome", outcome, "stage", stage, "duration_ms", time.Since(started).Milliseconds(), "request_id", core.RequestID(ctx)}
		if savedID != "" {
			attrs = append(attrs, "id", savedID)
		}
		core.Logger(s.app).Info("strategy_import", attrs...)
	}()
	user := core.UserFrom(ctx)
	if user.ID == "" {
		outcome = "forbidden"
		core.JSON(w, 401, map[string]any{"code": "AUTH_REQUIRED", "error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return
	}
	if !s.siteOwner(user) {
		outcome = "forbidden"
		core.JSON(w, 403, map[string]any{"code": "STRATEGY_FORBIDDEN", "error": core.RequestLanguage(r).Text("仅所有者可以修改策略。", "Only the workspace owner can edit strategies.")})
		return
	}
	if s.app.Cache == nil {
		outcome = "unavailable"
		s.unavailable(w, r)
		return
	}
	token, acquired, leaseErr := s.app.Cache.Acquire(ctx, importLeaseKey, importLeaseTTL)
	if leaseErr != nil {
		outcome = "unavailable"
		s.unavailable(w, r)
		return
	}
	if !acquired {
		outcome = "busy"
		core.JSON(w, 429, map[string]any{"code": "STRATEGY_IMPORT_BUSY", "error": core.RequestLanguage(r).Text("已有策略正在导入，请稍后再试。", "A strategy is already being imported. Please try again shortly.")})
		return
	}
	defer func() {
		release, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		_ = s.app.Cache.Release(release, importLeaseKey, token)
	}()
	// The import contract independently caps the encoded body at 80 KiB and
	// decoded script at 65,536 bytes; JSON escaping counts toward the body cap.
	r.Body = http.MaxBytesReader(w, r.Body, 80*1024)
	raw, err := io.ReadAll(r.Body)
	var body importRequest
	invalid := func() {
		core.JSON(w, 400, map[string]any{"code": "INVALID_STRATEGY_IMPORT", "error": core.RequestLanguage(r).Text("策略导入请求无效。", "Invalid strategy import request.")})
	}
	if err != nil || !utf8.Valid(raw) || rejectDuplicateKeys(raw) != nil {
		invalid()
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	decodeErr := dec.Decode(&body)
	r = core.WithRequestLanguage(r, body.Lang)
	ctx = r.Context()
	if decodeErr != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(body.Script) == "" || len(body.Script) > MaxDocumentBytes {
		invalid()
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		invalid()
		return
	}
	for key := range fields {
		if key != "script" && key != "source" && key != "lang" {
			invalid()
			return
		}
	}
	if sourceRaw, present := fields["source"]; present {
		var values map[string]json.RawMessage
		if json.Unmarshal(sourceRaw, &values) != nil || values == nil {
			invalid()
			return
		}
		for key, value := range values {
			if key != "url" && key != "commit" && key != "path" && key != "author" && key != "license" {
				invalid()
				return
			}
			var text any
			if json.Unmarshal(value, &text) != nil {
				invalid()
				return
			}
			if _, ok := text.(string); !ok {
				invalid()
				return
			}
		}
	}
	source := Source{URL: strings.TrimSpace(body.Source.URL), Commit: strings.TrimSpace(body.Source.Commit), Path: strings.TrimSpace(body.Source.Path), Author: strings.TrimSpace(body.Source.Author), License: strings.TrimSpace(body.Source.License)}
	for _, v := range []string{body.Source.URL, body.Source.Commit, body.Source.Path, body.Source.Author, body.Source.License} {
		if len(v) > 300 || strings.ContainsFunc(strings.TrimSpace(v), func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			invalid()
			return
		}
	}
	if source.URL != "" {
		u, err := url.Parse(source.URL)
		if err != nil || !strings.HasPrefix(source.URL, "https://") || u.Scheme != "https" || u.Host == "" || u.User != nil {
			invalid()
			return
		}
		source.URL = u.String()
		if len(source.URL) > 300 {
			invalid()
			return
		}
	}
	if !s.configured() || !s.canImport(user) || s.importScript == nil {
		outcome = "unavailable"
		s.unavailable(w, r)
		return
	}
	stage = "list"
	existing, err := s.store.List(ctx)
	if err != nil {
		outcome = "unavailable"
		s.unavailable(w, r)
		return
	}
	importCtx, cancelImport := context.WithDeadline(ctx, deadline.Add(-importStoreMargin))
	defer cancelImport()
	outcome = "unavailable"
	stage = "model"
	result, err := s.importScript(importCtx, body.Script)
	if err != nil || importCtx.Err() != nil || ctx.Err() != nil {
		outcome = "unavailable"
		s.unavailable(w, r)
		return
	}
	stage = "validate"
	outcome = "invalid"
	if len(result.Problems) > 0 {
		unsupported := []struct {
			Construct string `json:"construct"`
			Line      int    `json:"line"`
		}{}
		invalids := []struct {
			ZH string `json:"zh"`
			EN string `json:"en"`
		}{}
		for _, problem := range result.Problems {
			if problem.Kind == "unsupported" {
				unsupported = append(unsupported, struct {
					Construct string `json:"construct"`
					Line      int    `json:"line"`
				}{problem.Construct, problem.Line})
			} else {
				invalids = append(invalids, struct {
					ZH string `json:"zh"`
					EN string `json:"en"`
				}{problem.ZH, problem.EN})
			}
		}
		if len(unsupported) > 0 {
			outcome = "unsupported"
			core.JSON(w, 422, map[string]any{"code": "unsupported", "unsupported": unsupported})
		} else {
			core.JSON(w, 422, map[string]any{"code": "invalid_definition", "errors": invalids})
		}
		return
	}
	def := result.Definition
	def.Source = source
	renderedBytes, renderErr := renderedDefinitionSize(def)
	if !Validate(def).OK() || renderErr != nil || renderedBytes > maxRenderedDefinitionBytes {
		message := core.Copy("策略定义无效。", "The strategy definition is invalid.")
		core.JSON(w, 422, map[string]any{"code": "invalid_definition", "errors": []map[string]string{{"zh": message.Text(core.Chinese), "en": message.Text(core.English)}}})
		return
	}
	reserved := map[string]bool{}
	for _, row := range existing {
		reserved[row.Slug] = true
	}
	base := importSlug(def.Name)
	for candidate, attempts := 1, 0; attempts < importAttempts; candidate++ {
		slug := base
		if candidate > 1 {
			slug += "-" + strconv.Itoa(candidate)
		}
		if reservedImportSlug(slug) || reserved[slug] {
			continue
		}
		attempts++
		stage = "store"
		row, err := s.store.CreateDraft(ctx, slug, def, user.ID)
		if errors.Is(err, ErrSlugConflict) {
			continue
		}
		if err != nil {
			outcome = "unavailable"
			s.unavailable(w, r)
			return
		}
		outcome = "accepted"
		savedID = row.ID
		core.JSON(w, 200, map[string]any{"strategy": s.view(row, user, 0, core.RequestLanguage(r)), "rules": Describe(def)})
		return
	}
	outcome = "unavailable"
	s.unavailable(w, r)
}
func importSlug(name string) string {
	var out strings.Builder
	separator := false
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			width := 1
			if separator && out.Len() > 0 {
				width++
			}
			if out.Len()+width > 80 {
				break
			}
			if separator && out.Len() > 0 {
				out.WriteByte('-')
			}
			out.WriteRune(r)
			separator = false
			if out.Len() >= 80 {
				break
			}
		} else {
			separator = true
		}
	}
	if out.Len() == 0 {
		return "strategy"
	}
	return out.String()
}

func reservedImportSlug(slug string) bool {
	if slug == "scan" {
		return true
	}
	for _, builtin := range builtinSlugs() {
		if slug == builtin {
			return true
		}
	}
	return false
}
