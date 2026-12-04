package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/scan"
)

type cliSource struct {
	calls, news int
	err         error
}

func (s *cliSource) Compute(context.Context, time.Time) (scan.Result, error) {
	s.calls++
	return scan.Result{Feed: "delayed_sip", Candidates: []scan.Candidate{{Ticker: "TTEK", Entry: 40.37, Stop: 38.49, Target1: 44.13, RPct: 4.66, Decimals: 2}}}, s.err
}
func (s *cliSource) Headlines(context.Context, string, time.Time) ([]string, error) {
	s.news++
	return nil, errors.New("dry run must not request comments")
}
func TestDryRunFetchesWithoutWritesOrPush(t *testing.T) {
	source := &cliSource{}
	app := &core.App{Env: map[string]string{}}
	// No database or Telegram client exists: dry-run can only fetch from the provided source.
	var out bytes.Buffer
	err := runWithSource(context.Background(), []string{"run", "--dry-run", "--date", "2026-11-11", "--phase", "final"}, app, &out, source)
	if err != nil || source.calls != 1 || source.news != 0 || !strings.Contains(out.String(), "TTEK") || !strings.Contains(out.String(), "40.37") || !strings.Contains(out.String(), "44.13") {
		t.Fatal(err, out.String(), source)
	}
}
func TestCLIValidationAndUnavailable(t *testing.T) {
	source := &cliSource{}
	app := &core.App{Env: map[string]string{}}
	var out bytes.Buffer
	for _, args := range [][]string{nil, {"wrong"}, {"run", "--wat"}, {"run", "--phase", "final", "extra"}, {"run", "--phase", "bad"}, {"run", "--date", "2026-02-30"}} {
		if runWithSource(context.Background(), args, app, &out, source) == nil {
			t.Fatal(args)
		}
	}
	source.err = errors.New("source unavailable")
	if runWithSource(context.Background(), []string{"run", "--dry-run"}, app, &out, source) == nil {
		t.Fatal("source failure")
	}
	if runWithSource(context.Background(), []string{"run", "--phase", "final"}, app, &out, source) == nil {
		t.Fatal("unconfigured write")
	}
	if run(context.Background(), []string{"run", "--dry-run"}, app, &out) == nil {
		t.Fatal("unconfigured data")
	}
	if newYork().String() != "America/New_York" {
		t.Fatal("timezone")
	}
}

func TestRunPersistsThroughTheSameService(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/v1/rpc/scan_month_cost" {
			fmt.Fprint(w, `{"free":0,"paid":0}`)
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `[]`)
			return
		}
		if r.URL.Path != "/rest/v1/rpc/replace_scan_run" {
			t.Error(r.URL.Path)
		}
		writes++
		w.WriteHeader(204)
	}))
	defer server.Close()
	app := &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture", "APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
	defer app.Cache.Close()
	var out bytes.Buffer
	if err := runWithSource(context.Background(), []string{"run", "--date", "2026-11-11", "--phase", "final"}, app, &out, &cliSource{}); err != nil || writes != 1 || !strings.Contains(out.String(), "TTEK") {
		t.Fatal(err, writes, out.String())
	}
}

func TestWriteRequiresAnExplicitPhase(t *testing.T) {
	source := &cliSource{}
	app := &core.App{Env: map[string]string{}}
	var out bytes.Buffer
	err := runWithSource(context.Background(), []string{"run"}, app, &out, source)
	if err == nil || !strings.Contains(err.Error(), "usage:") || source.calls != 0 || source.news != 0 {
		t.Fatal(err, source)
	}
}

func (s *cliSource) Premarket(context.Context, time.Time) ([]scan.HotMover, error) {
	s.calls++
	return []scan.HotMover{{Symbol: "HOT", PreviousClose: 10, PreviousDollarVolume: 30e6, Price: 11, Volume: 1000, DollarVolume: 11000}}, s.err
}
func TestPremarketCLIPrintsWithoutPublishingInDryRun(t *testing.T) {
	app := &core.App{Env: map[string]string{"APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Cache: core.NewCache("")}
	defer app.Cache.Close()
	for _, dry := range []bool{true, false} {
		var out bytes.Buffer
		args := []string{"run", "--phase", "premarket", "--date", "2026-11-12"}
		if dry {
			args = append(args, "--dry-run")
		}
		source := &cliSource{}
		if err := runWithSource(context.Background(), args, app, &out, source); err != nil || !strings.Contains(out.String(), "HOT") || !strings.Contains(out.String(), "+10.00") || source.news != 0 {
			t.Fatal(err, out.String())
		}
		var list scan.HotList
		hit, _ := app.Cache.Get(context.Background(), "public:scan:hot:v1:2026-11-12", &list)
		if hit == dry {
			t.Fatal("publish", dry, hit)
		}
	}
}

func TestCLIReportsApplyingPendingCommentary(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `[]`)
			return
		}
		if r.URL.Path != "/rest/v1/rpc/replace_scan_run" {
			t.Error(r.URL.Path)
		}
		writes++
		w.WriteHeader(204)
	}))
	defer server.Close()
	app := &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture", "APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
	defer app.Cache.Close()
	run := scan.Run{TradeDate: "2026-11-11", Phase: "final", GeneratedAt: time.Date(2026, 11, 11, 21, 20, 0, 0, time.UTC)}
	rows := []scan.Row{{Candidate: scan.Candidate{Ticker: "TTEK", Entry: 40.37}, Free: &scan.Comment{Quality: "A", Catalyst: "known", Text: "等待触发", RiskFlags: []string{"财报临近"}}}}
	snapshot := map[string]any{"run": run, "rows": rows, "free": scan.TierUsage{Status: "complete"}, "paid": scan.TierUsage{Status: "unconfigured"}}
	_ = app.Cache.SetShared(context.Background(), "public:scan:pending-save:v1:2026-11-11:final", snapshot, time.Hour)
	var out bytes.Buffer
	source := &cliSource{}
	err := runWithSource(context.Background(), []string{"run", "--date", "2026-11-11", "--phase", "final"}, app, &out, source)
	if err != nil || source.calls != 0 || writes != 1 || !strings.Contains(out.String(), "Applied pending commentary.") {
		t.Fatal(err, source.calls, writes, out.String())
	}
}

func TestCLIRecomputesUnappliedPendingEntry(t *testing.T) {
	for _, older := range []bool{false, true} {
		writes := 0
		at := time.Date(2026, 11, 11, 21, 20, 0, 0, time.UTC)
		current := at
		if older {
			current = current.Add(time.Hour)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				fmt.Fprintf(w, `[{"generated_at":%q}]`, current.Format(time.RFC3339Nano))
				return
			}
			if r.URL.Path == "/rest/v1/rpc/scan_month_cost" {
				fmt.Fprint(w, `{"free":0,"paid":0}`)
				return
			}
			if r.URL.Path != "/rest/v1/rpc/replace_scan_run" {
				t.Error(r.URL.Path)
			}
			writes++
			w.WriteHeader(204)
		}))
		app := &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture", "APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
		snapshot := map[string]any{"run": scan.Run{TradeDate: "2026-11-11", Phase: "final", GeneratedAt: at}, "rows": []scan.Row{{Candidate: scan.Candidate{Ticker: "STALE", Entry: 123.45}}}, "free": scan.TierUsage{Status: "unconfigured"}, "paid": scan.TierUsage{Status: "unconfigured"}}
		_ = app.Cache.SetShared(context.Background(), "public:scan:pending-save:v1:2026-11-11:final", snapshot, time.Hour)
		var out bytes.Buffer
		source := &cliSource{}
		err := runWithSource(context.Background(), []string{"run", "--date", "2026-11-11", "--phase", "final"}, app, &out, source)
		server.Close()
		app.Cache.Close()
		if err != nil || source.calls != 1 || writes != 1 || strings.Contains(out.String(), "STALE") || strings.Contains(out.String(), "Applied pending") || !strings.Contains(out.String(), "40.37") {
			t.Fatal(older, err, source.calls, writes, out.String())
		}
	}
}
