package market

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// longFixture marks the regular daily work done for the fixture's 2026-10-23 slot, so the pre-warm may run.
func longFixture(t *testing.T) (*Service, *miniredis.Miniredis, func() []string) {
	t.Helper()
	var calls []string
	var s *Service
	s, redis, _ := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("range") == "5y" {
			calls = append(calls, strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/"))
		}
		return jsonResponse(dailyChart(s.now().Add(-700*24*time.Hour).Unix(), s.now().Add(-24*time.Hour).Unix())), nil
	})
	sharedDaily(t, s, "status", M{"backfilledAt": iso(s.now())})
	sharedDaily(t, s, "daily:complete:2026-10-23", true)
	return s, redis, func() []string { return calls }
}

func prewarmUniverse() []string {
	out := []string{}
	for _, ticker := range slices.Concat(homeDailyUniverse(), dailyUniverse, leaderTickers(), hotUniverse) {
		if !strings.HasSuffix(ticker, "=F") && !slices.Contains(out, ticker) {
			out = append(out, ticker)
		}
	}
	return out
}

func TestOHLCVHotTickerStoredAndAnonymousReadable(t *testing.T) {
	var s *Service
	s, _, _ = dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(dailyChart(s.now().Add(-24 * time.Hour).Unix())), nil
	})
	ctx := context.Background()
	for _, ticker := range []string{"GOOGL", "T", "BAC"} {
		if slices.Contains(hotUniverse, ticker) {
			t.Fatal("hot list repeats a covered ticker", ticker)
		}
	}
	tickers := s.dailyTickers(ctx)
	if !slices.Contains(tickers, "SOXL") || !StoredTicker("SOXL") {
		t.Fatal("hot ticker missing from the store universe")
	}
	sharedDaily(t, s, "backfill:universe", []string{"SOXL"})
	s.syncDailyOHLCV(ctx)
	mux := http.NewServeMux()
	s.Register(mux)
	code, v := request(t, mux, "/api/bars?symbol=SOXL&exchange=US&interval=1d&nBars=100")
	if code != 200 || len(arr(v["bars"])) != 1 || v["cached"] != true {
		t.Fatal(code, v)
	}
}

func TestOHLCVLongPrewarmFillsMissingOnly(t *testing.T) {
	s, _, calls := longFixture(t)
	ctx := context.Background()
	missing := []string{"SOXL", "AAPL", "XLK"}
	for _, ticker := range prewarmUniverse() {
		if !slices.Contains(missing, ticker) {
			if err := s.store().SetShared(ctx, longDailyKey(ticker), M{"bars": []any{}}, 7*24*time.Hour); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.prewarmLongDaily(ctx)
	if got := slices.Sorted(slices.Values(calls())); !slices.Equal(got, slices.Sorted(slices.Values(missing))) {
		t.Fatal("pre-warm calls", got)
	}
	s.prewarmLongDaily(ctx)
	if len(calls()) != 3 {
		t.Fatal("nothing due still called upstream", calls())
	}
	mux := http.NewServeMux()
	s.Register(mux)
	if code, v := request(t, mux, "/api/bars?symbol=SOXL&exchange=US&interval=1d&nBars=1000"); code != 200 || len(arr(v["bars"])) != 2 {
		t.Fatal("anonymous long read", code, v)
	}
	for _, ticker := range []string{"MES=F", "MNQ=F"} {
		if ok, _ := s.store().Get(ctx, longDailyKey(ticker), nil); ok {
			t.Fatal("futures pre-warmed", ticker)
		}
	}
}

func TestOHLCVLongPrewarmHonoursStop(t *testing.T) {
	s, _, calls := longFixture(t)
	sharedDaily(t, s, "stopped", true)
	s.prewarmLongDaily(context.Background())
	if len(calls()) != 0 {
		t.Fatal("stopped pre-warm called upstream", calls())
	}
}

func TestOHLCVLongPrewarmWaitsForDailyPass(t *testing.T) {
	s, _, calls := longFixture(t)
	ctx := context.Background()
	sharedDaily(t, s, "daily:complete:2026-10-23", false)
	sharedDaily(t, s, "daily:cursor", dailyCursor{Date: "2026-10-23", Tickers: []string{"AAPL"}, Failed: []string{}})
	s.prewarmLongDaily(ctx)
	if len(calls()) != 0 {
		t.Fatal("pre-warm ran ahead of the daily pass", calls())
	}
	s.syncDailyOHLCV(ctx)
	s.prewarmLongDaily(ctx)
	if len(calls()) == 0 {
		t.Fatal("pre-warm did not resume after the daily pass")
	}
}

func TestOHLCVLongPrewarmSpreadsExpiry(t *testing.T) {
	s, redis, calls := longFixture(t)
	s.prewarmLongDaily(context.Background())
	hours := map[int]bool{}
	for _, ticker := range calls() {
		ttl := redis.TTL(physicalCacheKey(longDailyKey(ticker)))
		if ttl < 24*time.Hour || ttl >= 8*24*time.Hour {
			t.Fatal("snapshot TTL out of range", ticker, ttl)
		}
		hours[int(s.now().Add(ttl).Unix()/3600)] = true
	}
	if len(calls()) < 10 || len(hours) < len(calls())/2 {
		t.Fatal("burst expires together", len(calls()), len(hours))
	}
}

func TestOHLCVLongPrewarmLogCounts(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(logger)
	pass := func() M {
		var line M
		for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			if strings.Contains(raw, "ohlcv_long_daily_pass") {
				_ = json.Unmarshal([]byte(raw), &line)
			}
		}
		logs.Reset()
		return line
	}
	want := func(line M, due, filled, present, missing, stopped float64) {
		t.Helper()
		if n(line["due"]) != due || n(line["filled"]) != filled || n(line["present"]) != present || n(line["missing"]) != missing || n(line["skipped_stop"]) != stopped || n(line["skipped_budget"]) != 0 {
			t.Fatal("pass counts", line)
		}
	}
	var s *Service
	s, _, _ = dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/SPCX") {
			return htmlResponse("not found", 404), nil
		}
		return jsonResponse(dailyChart(s.now().Add(-24 * time.Hour).Unix())), nil
	})
	sharedDaily(t, s, "status", M{"backfilledAt": iso(s.now())})
	sharedDaily(t, s, "daily:complete:2026-10-23", true)
	ctx := context.Background()
	universe := prewarmUniverse()
	for _, ticker := range universe {
		if !slices.Contains([]string{"AAPL", "SOXL", "SPCX"}, ticker) {
			_ = s.store().SetShared(ctx, longDailyKey(ticker), M{"bars": []any{}}, 7*24*time.Hour)
		}
	}
	s.prewarmLongDaily(ctx)
	total := float64(len(universe))
	want(pass(), total, 2, total-3, 1, 0)

	limited, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return htmlResponse("slow down", 429), nil
	})
	sharedDaily(t, limited, "status", M{"backfilledAt": iso(limited.now())})
	sharedDaily(t, limited, "daily:complete:2026-10-23", true)
	limited.prewarmLongDaily(ctx)
	want(pass(), total, 0, 0, 0, total)
}
