package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func importFixture(t *testing.T) (*Service, *memoryStore, *int) {
	t.Helper()
	s, store, _ := serviceFixture(t)
	s.app.Env["OWNER_USER_ID"] = "owner"
	s.app.Env["ANTHROPIC_API_KEY"] = "fixture"
	calls := new(int)
	s.SetImporter(func(ctx context.Context, script string) (ImportResult, error) {
		*calls++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > importDeadline || time.Until(deadline) <= 0 {
			t.Error("missing handler deadline")
		}
		def := CoreV2()
		def.Name = "Owner title"
		def.Source = Source{URL: "https://model.invalid/", Author: "Claude private", Copyright: "Claude private"}
		return ImportResult{Definition: def}, nil
	})
	return s, store, calls
}
func importBody(script string, source any) string {
	request := map[string]any{"script": script}
	if source != nil {
		request["source"] = source
	}
	raw, _ := json.Marshal(request)
	return string(raw)
}
func validImportBody() string {
	return importBody(`strategy("Owner title")`, map[string]string{"url": " https://example.com/source ", "commit": " abc123 ", "path": " sample.pine ", "author": " Owner ", "license": " MIT "})
}

func TestImportRequestValidation(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"not JSON", "no"}, {"empty", "{}"}, {"blank", `{"script":"  "}`}, {"script null", `{"script":null}`},
		{"duplicate", `{"script":"one","script":"two"}`}, {"nested duplicate", `{"script":"x","source":{"url":"","url":""}}`},
		{"unknown", `{"script":"x","extra":true}`}, {"nested unknown", `{"script":"x","source":{"copyright":"x"}}`},
		{"case", `{"Script":"x"}`}, {"source null", `{"script":"x","source":null}`}, {"source number", `{"script":"x","source":4}`},
		{"source value null", `{"script":"x","source":{"author":null}}`}, {"source value number", `{"script":"x","source":{"author":4}}`},
		{"large script", importBody(strings.Repeat("x", 65537), nil)},
		{"large body", `{"script":"x","source":{"author":"` + strings.Repeat("x", 80*1024) + `"}}`},
		{"large source", importBody("x", map[string]string{"author": strings.Repeat("x", 301)})},
		{"source bytes", importBody("x", map[string]string{"author": strings.Repeat("中", 101)})},
		{"http", importBody("x", map[string]string{"url": "http://example.com"})},
		{"relative", importBody("x", map[string]string{"url": "/source"})},
		{"url no host", importBody("x", map[string]string{"url": "https://"})},
		{"url credentials", importBody("x", map[string]string{"url": "https://user:secret@example.com"})},
		{"extra JSON", validImportBody() + "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, calls := importFixture(t)
			status, out := callAPI(t, s, "POST", "/api/strategies/import", tc.body, core.User{ID: "owner"})
			if status != 400 || out["code"] != "INVALID_STRATEGY_IMPORT" || *calls != 0 || len(store.rows) != 1 {
				t.Fatal(status, out, *calls)
			}
		})
	}
}

func TestImportEncodedBodyLimit(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"exact body limit", validImportBody() + strings.Repeat(" ", 80*1024-len(validImportBody())), 200},
		{"body one byte over", validImportBody() + strings.Repeat(" ", 80*1024+1-len(validImportBody())), 400},
		{"escaped script within decoded limit", importBody(strings.Repeat(`\`, MaxDocumentBytes), nil), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, calls := importFixture(t)
			status, out := callAPI(t, s, "POST", "/api/strategies/import", tc.body, core.User{ID: "owner"})
			if status != tc.status || (status == 400 && (out["code"] != "INVALID_STRATEGY_IMPORT" || *calls != 0)) {
				t.Fatal(status, out, *calls)
			}
		})
	}
}

type unreadBody struct{ reads int }

func (b *unreadBody) Read([]byte) (int, error) { b.reads++; return 0, errors.New("must not read body") }
func (*unreadBody) Close() error               { return nil }
func TestImportAuthorizationBeforeBody(t *testing.T) {
	for _, tc := range []struct {
		user core.User
		code int
	}{{core.User{}, 401}, {core.User{ID: "other"}, 403}} {
		s, _, calls := importFixture(t)
		var logs bytes.Buffer
		s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		body := &unreadBody{}
		req := httptest.NewRequest("POST", "/api/strategies/import", nil)
		req.Body = body
		req = req.WithContext(core.WithUser(req.Context(), tc.user))
		mux := http.NewServeMux()
		s.Register(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != tc.code || body.reads != 0 || *calls != 0 || !strings.Contains(logs.String(), "outcome=forbidden") || strings.Contains(logs.String(), "outcome=invalid") {
			t.Fatal(w.Code, body.reads, *calls, logs.String())
		}
	}
}
func TestImportAcceptedPrivateDraft(t *testing.T) {
	s, store, calls := importFixture(t)
	status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
	if status != 200 || *calls != 1 || len(store.rows) != 2 {
		t.Fatal(status, out, *calls)
	}
	row := store.rows[1]
	expected := Source{URL: "https://example.com/source", Commit: "abc123", Path: "sample.pine", Author: "Owner", License: "MIT"}
	if row.Slug != "owner-title" || row.Name != "Owner title" || row.Status != "draft" || row.Visibility != "private" || row.OwnerUserID == nil || *row.OwnerUserID != "owner" || !reflect.DeepEqual(row.Definition.Source, expected) {
		t.Fatal(row)
	}
	view := out["strategy"].(map[string]any)
	if view["canEdit"] != true || view["builtin"] != false || out["rules"] == nil || !Validate(row.Definition).OK() {
		t.Fatal(out)
	}
	if code, _ := callAPI(t, s, "GET", "/api/strategies/owner-title", "", core.User{ID: "other"}); code != 404 {
		t.Fatal(code)
	}
}
func TestImportProblemsAndSafeErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		result        ImportResult
		err           error
		status        int
		code, outcome string
	}{
		{"unsupported", ImportResult{Problems: []ImportProblem{{Kind: "unsupported", Construct: "request.security", Line: 4}}}, nil, 422, "unsupported", "unsupported"},
		{"invalid", ImportResult{Problems: []ImportProblem{{Kind: "invalid", ZH: "定义无效。", EN: "Invalid definition."}}}, nil, 422, "invalid_definition", "invalid"},
		{"model error", ImportResult{}, errors.New("Claude private model response"), 503, "STRATEGIES_UNAVAILABLE", "unavailable"},
		{"canceled", ImportResult{}, context.Canceled, 503, "STRATEGIES_UNAVAILABLE", "unavailable"},
		{"invalid accepted definition", ImportResult{Definition: Definition{Name: "Untrusted invalid name"}}, nil, 422, "invalid_definition", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, _ := importFixture(t)
			var logs bytes.Buffer
			s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			s.SetImporter(func(context.Context, string) (ImportResult, error) { return tc.result, tc.err })
			status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
			raw, _ := json.Marshal(out)
			if status != tc.status || out["code"] != tc.code || len(store.rows) != 1 || strings.Count(logs.String(), "msg=strategy_import ") != 1 || !strings.Contains(logs.String(), "outcome="+tc.outcome) {
				t.Fatal(status, out, logs.String())
			}
			for _, secret := range []string{"Claude", "private model response", "strategy(\"Owner title\")", "Untrusted invalid name"} {
				if strings.Contains(string(raw), secret) || strings.Contains(logs.String(), secret) {
					t.Fatal("text leaked", string(raw), logs.String())
				}
			}
			if tc.code == "unsupported" {
				item := out["unsupported"].([]any)[0].(map[string]any)
				if item["construct"] != "request.security" || item["line"] != float64(4) {
					t.Fatal(out)
				}
			}
		})
	}
}
func TestImportUnavailableBeforeModel(t *testing.T) {
	for _, kind := range []string{"key", "store", "function", "market keys"} {
		t.Run(kind, func(t *testing.T) {
			s, store, calls := importFixture(t)
			switch kind {
			case "key":
				s.app.Env["ANTHROPIC_API_KEY"] = ""
			case "store":
				store.fail = true
			case "function":
				s.SetImporter(nil)
			case "market keys":
				delete(s.app.Env, "APCA_API_KEY_ID")
				delete(s.app.Env, "APCA_API_SECRET_KEY")
			}
			status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
			if status != 503 || out["code"] != "STRATEGIES_UNAVAILABLE" || *calls != 0 || out["strategies"] == nil || out["signals"] == nil {
				t.Fatal(status, out, *calls)
			}
		})
	}
}
func TestImportBusyIsSharedLease(t *testing.T) {
	s, _, _ := importFixture(t)
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { s.app.Cache.Close() })
	entered := make(chan struct{})
	release := make(chan struct{})
	s.SetImporter(func(context.Context, string) (ImportResult, error) {
		close(entered)
		<-release
		return ImportResult{}, ErrUnavailable
	})
	done := make(chan int, 1)
	go func() {
		mux := http.NewServeMux()
		s.Register(mux)
		r := httptest.NewRequest("POST", "/api/strategies/import", strings.NewReader(validImportBody()))
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "owner"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		done <- w.Code
	}()
	<-entered
	second, _, calls := importFixture(t)
	second.app.Cache = core.NewCache("redis://" + redis.Addr())
	defer second.app.Cache.Close()
	status, out := callAPI(t, second, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
	close(release)
	if first := <-done; first != 503 {
		t.Fatal(first)
	}
	if status != 429 || out["code"] != "STRATEGY_IMPORT_BUSY" || *calls != 0 {
		t.Fatal(status, out, *calls)
	}
}
func TestCanImportContract(t *testing.T) {
	for _, key := range []bool{false, true} {
		for _, user := range []string{"owner", "other"} {
			for _, unavailable := range []bool{false, true} {
				s, store, _ := importFixture(t)
				if !key {
					s.app.Env["ANTHROPIC_API_KEY"] = ""
				}
				store.fail = unavailable
				status, out := callAPI(t, s, "GET", "/api/strategies", "", core.User{ID: user})
				wantStatus := 200
				if unavailable {
					wantStatus = 503
				}
				if status != wantStatus || out["canImport"] != (key && user == "owner") {
					t.Fatal(key, user, unavailable, status, out)
				}
			}
		}
	}
}
func TestDraftsDoNotRun(t *testing.T) {
	s, store, source := serviceFixture(t)
	store.rows[0].Status = "draft"
	if stats, err := s.execute(context.Background()); err != nil || stats.Strategies != 0 || source.calls != 0 || store.saves != 0 {
		t.Fatal(stats, err, source.calls, store.saves)
	}
}
func TestDetailRetainsAllActiveSignals(t *testing.T) {
	s, store, _ := serviceFixture(t)
	now := s.now()
	for i := 0; i < 110; i++ {
		store.signals = append(store.signals, Signal{ID: fmt.Sprint(i), StrategyID: "builtin", Symbol: fmt.Sprint(i), Status: "exit", SignalAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	for i, status := range []string{"open", "pending", "open"} {
		store.signals = append(store.signals, Signal{ID: "active" + fmt.Sprint(i), StrategyID: "builtin", Symbol: "active" + fmt.Sprint(i), Status: status, SignalAt: now.Add(-time.Duration(200+i) * time.Minute)})
	}
	code, out := callAPI(t, s, "GET", "/api/strategies/c41-core-v2", "", core.User{ID: "user"})
	rows := out["signals"].([]any)
	if code != 200 || len(rows) != 103 || out["openCount"] != float64(2) {
		t.Fatal(code, len(rows), out)
	}
	for i, row := range rows {
		status := row.(map[string]any)["status"]
		if i < 3 && (status != "open" && status != "pending") {
			t.Fatal("active group not first")
		}
		if i >= 3 && status != "exit" {
			t.Fatal("ended group mixed")
		}
	}
	for start, end := range map[int]int{0: 3, 3: 103} {
		for i := start + 1; i < end; i++ {
			previous, _ := time.Parse(time.RFC3339, rows[i-1].(map[string]any)["signalAt"].(string))
			current, _ := time.Parse(time.RFC3339, rows[i].(map[string]any)["signalAt"].(string))
			if current.After(previous) {
				t.Fatal("signal group not newest first")
			}
		}
	}

}

var _ io.ReadCloser = (*unreadBody)(nil)

func TestOptionalImportSourceRemainsEngineValid(t *testing.T) {
	for _, source := range []any{nil, map[string]string{}, map[string]string{"author": "Owner"}, map[string]string{"url": "https://example.com"}} {
		s, store, _ := importFixture(t)
		status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(`strategy("Owner title")`, source), core.User{ID: "owner"})
		if status != 200 || len(store.rows) != 2 || !Validate(store.rows[1].Definition).OK() {
			t.Fatal(source, status, out)
		}
		if _, err := Evaluate(store.rows[1].Definition, makeBars(240)); err != nil {
			t.Fatal(err)
		}
	}
}

type conflictingDraftStore struct {
	repository
	attempts int
	always   bool
}

func (c *conflictingDraftStore) CreateDraft(ctx context.Context, slug string, d Definition, owner string) (Strategy, error) {
	c.attempts++
	if c.always || c.attempts == 1 {
		return Strategy{}, ErrSlugConflict
	}
	return c.repository.CreateDraft(ctx, slug, d, owner)
}
func TestImportSlugsAndBoundedConflicts(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"A Name!", "a-name"}, {"策略", "strategy"}, {"scan", "scan-2"}, {"c41-core-v2", "c41-core-v2-2"}, {"  A---B  ", "a-b"}} {
		s, store, _ := importFixture(t)
		s.SetImporter(func(context.Context, string) (ImportResult, error) {
			d := simple()
			d.Name = tc.name
			return ImportResult{Definition: d}, nil
		})
		status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
		if status != 200 || store.rows[len(store.rows)-1].Slug != tc.want {
			t.Fatal(tc, status, out)
		}
		if err := store.Seed(context.Background(), CoreV2()); err != nil || store.rows[0].OwnerUserID != nil {
			t.Fatal("seed disturbed")
		}
	}
	for _, always := range []bool{false, true} {
		s, store, _ := importFixture(t)
		conflict := &conflictingDraftStore{repository: store, always: always}
		s.store = conflict
		status, out := callAPI(t, s, "POST", "/api/strategies/import", validImportBody(), core.User{ID: "owner"})
		if always {
			if status != 503 || conflict.attempts != importAttempts {
				t.Fatal(status, conflict.attempts, out)
			}
		} else if status != 200 || conflict.attempts != 2 || store.rows[1].Slug != "owner-title-2" {
			t.Fatal(status, conflict.attempts, out)
		}
	}
	if len(importSlug(strings.Repeat("a", 300))) != 80 || len(importSlug(strings.Repeat("a", 79)+" B")) > 80 || strings.HasSuffix(importSlug(strings.Repeat("a", 79)+" B"), "-") {
		t.Fatal("unbounded slug")
	}
}

func TestImportExactScriptLimitAndCanceledResult(t *testing.T) {
	s, store, _ := importFixture(t)
	status, out := callAPI(t, s, "POST", "/api/strategies/import", importBody(strings.Repeat("x", 65536), map[string]string{"author": strings.Repeat("中", 100)}), core.User{ID: "owner"})
	if status != 200 || len(store.rows) != 2 {
		t.Fatal(status, out)
	}
	s, store, _ = importFixture(t)
	ctx, cancel := context.WithCancel(core.WithUser(context.Background(), core.User{ID: "owner"}))
	s.SetImporter(func(context.Context, string) (ImportResult, error) {
		cancel()
		return ImportResult{Definition: simple()}, nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest("POST", "/api/strategies/import", strings.NewReader(validImportBody())).WithContext(ctx)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 503 || len(store.rows) != 1 {
		t.Fatal(w.Code, len(store.rows))
	}
}

type importDeadlineWriter struct {
	*httptest.ResponseRecorder
	reads, writes []time.Time
}

func (w *importDeadlineWriter) SetReadDeadline(at time.Time) error {
	w.reads = append(w.reads, at)
	return nil
}
func (w *importDeadlineWriter) SetWriteDeadline(at time.Time) error {
	w.writes = append(w.writes, at)
	return nil
}
func TestImportTransportUsesAndResetsDeadline(t *testing.T) {
	s, _, _ := importFixture(t)
	var deadline time.Time
	s.SetImporter(func(ctx context.Context, _ string) (ImportResult, error) {
		deadline, _ = ctx.Deadline()
		return ImportResult{}, ErrUnavailable
	})
	req := httptest.NewRequest("POST", "/api/strategies/import", strings.NewReader(validImportBody()))
	req = req.WithContext(core.WithUser(req.Context(), core.User{ID: "owner"}))
	writer := &importDeadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(writer, req)
	if writer.Code != 503 || len(writer.reads) != 2 || len(writer.writes) != 2 || !writer.reads[0].Equal(deadline.Add(importStoreMargin)) || !writer.writes[0].Equal(deadline.Add(importStoreMargin)) || !writer.reads[1].IsZero() || !writer.writes[1].IsZero() {
		t.Fatal(writer.Code, writer.reads, writer.writes, deadline)
	}
}
