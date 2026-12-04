package scan

import (
	"bytes"
	"context"
	"errors"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRunCompletionCountsIncludingEmpty(t *testing.T) {
	for _, empty := range []bool{false, true} {
		s, f, source := fixtureService(t)
		if empty {
			source.result = emptyResult()
		}
		source.result.Excluded = []Excluded{{Ticker: "LOCKED", Reason: "locked"}}
		source.result.ExcludedCounts = map[string]int{"locked": 100}
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		day, _ := ParseDate("2026-11-11")
		run, err := s.execute(context.Background(), day, "final")
		if err != nil {
			t.Fatal(err)
		}
		want := "candidates=1"
		if empty {
			want = "candidates=0"
		}
		for _, field := range []string{"scan_run_complete", "date=2026-11-11", "phase=final", "attempt=1", "duration_ms=", want, "excluded=100", "free_status=" + run.Free.Status, "paid_status=" + run.Paid.Status} {
			if !strings.Contains(logs.String(), field) {
				t.Fatal(field, logs.String())
			}
		}
		if strings.Count(logs.String(), "scan_run_complete") != 1 {
			t.Fatal(logs.String())
		}
	}
}
func TestScanReadCacheKeepsPlanLiveAndInvalidatesSave(t *testing.T) {
	s, f, _ := fixtureService(t)
	run := sampleRun(t)
	f.run = runRecord(run)
	plans := 0
	f.app.CurrentPlan = func(context.Context, string) (string, error) { plans++; return "free", nil }
	for range 2 {
		if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if f.calls != 2 || plans != 2 {
		t.Fatal("decoded run should load once; plan twice", f.calls, plans)
	}
	run.GeneratedAt = run.GeneratedAt.Add(time.Second)
	run.Rows[0].Entry = 77
	if err := s.store.Save(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if w := apiResponse(t, s, "/api/scan", "alice"); w.Code != 200 || !strings.Contains(w.Body.String(), `"entry":77`) {
		t.Fatal(w.Code, w.Body)
	}
	if f.calls != 5 || plans != 3 {
		t.Fatal(f.calls, plans)
	}
	// Explicit date entries are independent and share the same invalidation revision.
	if _, _, err := s.store.Load(context.Background(), run.TradeDate); err != nil {
		t.Fatal(err)
	}
	calls := f.calls
	if _, _, err := s.store.Load(context.Background(), run.TradeDate); err != nil || f.calls != calls {
		t.Fatal(err, f.calls, calls)
	}
}
func TestScanStoreFailuresAreHourlyAndBounded(t *testing.T) {
	s, f, _ := fixtureService(t)
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	s.store.now = func() time.Time { return now }
	f.fail = true
	for range 2 {
		_, _ = s.store.HasRun(context.Background(), "2026-11-11", "final")
	}
	now = now.Add(time.Hour)
	_, _ = s.store.HasRun(context.Background(), "2026-11-11", "final")
	if strings.Count(logs.String(), "scan_store_failed") != 2 || !strings.Contains(logs.String(), "status=404 class=http") || strings.Contains(logs.String(), "service-fixture") || strings.Contains(logs.String(), "http://") {
		t.Fatal(logs.String())
	}
}
func TestDataFailuresKeepBoundedCause(t *testing.T) {
	var logs bytes.Buffer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503); w.Write([]byte("private body")) }))
	defer server.Close()
	app := &core.App{Client: server.Client(), Logger: slog.New(slog.NewTextHandler(&logs, nil)), Env: map[string]string{}}
	d := NewData(app, func(context.Context, string, url.Values, any) error { return errors.New("private key") })
	d.pace = func(context.Context) error { return nil }
	d.sleep = func(context.Context, time.Duration) error { return nil }
	now := time.Now()
	d.now = func() time.Time { return now }
	for range 2 {
		_, _ = d.get(context.Background(), server.URL, "/v2/assets", nil, new(any))
	}
	now = now.Add(time.Hour)
	_, _ = d.get(context.Background(), server.URL, "/v2/assets", nil, new(any))
	if strings.Count(logs.String(), "scan_data_failed") != 2 || !strings.Contains(logs.String(), "status=503 class=server") || strings.Contains(logs.String(), "private") || strings.Contains(logs.String(), server.URL) {
		t.Fatal(logs.String())
	}
}

func TestHotCompletionLog(t *testing.T) {
	s, f, _ := hotServiceFixture(t)
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	day, _ := DateAt(s.now())
	list, err := s.executeHot(context.Background(), day)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(logs.String(), "hot_list_complete") != 1 || !strings.Contains(logs.String(), "date="+list.Date) || !strings.Contains(logs.String(), "symbols=") || !strings.Contains(logs.String(), "duration_ms=") {
		t.Fatal(logs.String())
	}
}
