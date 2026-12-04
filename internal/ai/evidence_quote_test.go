package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

func TestResearchQuoteStopBlocksYahooAndAnonymousMiss(t *testing.T) {
	calls := 0
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { calls++; return mockResponse(yahooFixture()), nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	if err := s.app.Cache.SetShared(ctx, "ohlcv:v1:stopped", true, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loadDailyQuote(ctx, "NVDA"); !errors.Is(err, core.ErrSourceCooldown) || calls != 0 {
		t.Fatal(err, calls)
	}
	if err := s.app.Cache.Delete(ctx, "ohlcv:v1:stopped"); err != nil {
		t.Fatal(err)
	}
	entries := s.app.Cache.Status()["memoryEntries"]
	if _, err := s.loadDailyQuote(context.Background(), "AAPL"); err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
	if s.app.Cache.Status()["memoryEntries"] != entries {
		t.Fatal("anonymous miss created a cache key")
	}
}

func TestResearchQuoteUsesStoreAndLatestSpark(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("stored quote called upstream"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	now := time.Now().Unix()
	series := M{"t": []int64{now - 86400}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}}
	for key, value := range map[string]M{
		"ohlcv:v1:US:NVDA:1d":               series,
		"public:scheduled:v1:spark:NVDA:1d": {"NVDA": M{"timestamp": []any{now}, "close": []any{105}, "previousClose": 102}, "fetchedAt": nowISO()},
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	price, _ := numeric(result.Value["price"])
	if err != nil || price != 105 || len(core.Array(result.Value["bars"])) != 1 {
		t.Fatal(result, err)
	}
	// The live store wins over the 2-minute fallback cache without being copied into another key.
	if err = s.app.Cache.SetShared(ctx, "public:scheduled:v1:spark:NVDA:1d", M{"NVDA": M{"timestamp": []any{now + 1}, "close": []any{106}}, "fetchedAt": nowISO()}, time.Hour); err != nil {
		t.Fatal(err)
	}
	result, err = s.loadDailyQuote(ctx, "NVDA")
	price, _ = numeric(result.Value["price"])
	if err != nil || price != 106 {
		t.Fatal(result, err)
	}
}

func TestResearchQuoteServesStaleDuringStop(t *testing.T) {
	calls := 0
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { calls++; return mockResponse(yahooFixture()), nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	key := "data:research:yahoo:daily:v1:NVDA"
	if err := s.app.Cache.Set(ctx, key, M{"at": time.Now().Add(-3 * time.Minute).UnixMilli(), "value": M{"price": 105, "bars": []any{}}}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.app.Cache.Set(ctx, "ohlcv:v1:stopped", true, time.Hour); err != nil {
		t.Fatal(err)
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	if err != nil || !result.Stale || calls != 0 {
		t.Fatal(result, err, calls)
	}
}

func TestResearchQuoteOldSparkCannotOverrideNewQuote(t *testing.T) {
	calls := 0
	now := time.Now()
	var data M
	if err := json.Unmarshal([]byte(yahooFixture()), &data); err != nil {
		t.Fatal(err)
	}
	meta := core.Object(core.Object(indexed(core.Object(data["chart"])["result"], 0))["meta"])
	meta["regularMarketPrice"], meta["regularMarketTime"] = 110, now.Unix()
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { calls++; return mockResponse(encode(data)), nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	for key, value := range map[string]M{
		"ohlcv:v1:US:NVDA:1d":               {"t": []int64{now.Add(-24 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}},
		"public:scheduled:v1:spark:NVDA:1d": {"NVDA": M{"timestamp": []any{now.Add(-24 * time.Hour).Unix()}, "close": []any{90}}, "fetchedAt": nowISO()},
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	price, _ := numeric(result.Value["price"])
	if err != nil || price != 110 || calls != 1 {
		t.Fatal(price, calls, err)
	}
}

func TestResearchQuoteStoppedPrefersNewerDailyOverOldSpark(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("stopped quote called upstream"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	now := time.Now()
	for key, value := range map[string]any{
		"ohlcv:v1:US:NVDA:1d":               M{"t": []int64{now.Add(-24 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}},
		"public:scheduled:v1:spark:NVDA:1d": M{"NVDA": M{"timestamp": []any{now.Add(-48 * time.Hour).Unix()}, "close": []any{90}}, "fetchedAt": nowISO()},
		"ohlcv:v1:stopped":                  true,
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	price, _ := numeric(result.Value["price"])
	if err != nil || price != 102 || !result.Stale || result.Value["stale"] != true || result.Value["status"] != "daily" {
		t.Fatal(result, err)
	}
	data, err := s.collect(ctx, ResearchInput{Symbol: "NVDA"}, func(M) {})
	if err != nil || data["stale"] != true {
		t.Fatal(data, err)
	}
	mc := marketContext{feed: market.New(s.app), quote: func(context.Context, string) (M, error) { return result.Value, nil }}
	if row := mc.watchRow(ctx, "NVDA"); row["status"] != "daily" {
		t.Fatal(row)
	}
}

func TestResearchQuoteStoredSparkDoesNotHideNewerCachedQuote(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("cache hit fetched upstream"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	now := time.Now()
	values := map[string]any{
		"ohlcv:v1:US:NVDA:1d":               M{"t": []int64{now.Add(-24 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}},
		"public:scheduled:v1:spark:NVDA:1d": M{"NVDA": M{"timestamp": []any{now.Add(-5 * time.Minute).Unix()}, "close": []any{105}}},
		"data:research:yahoo:daily:v1:NVDA": M{"at": now.UnixMilli(), "value": M{"price": 110, "asOf": now.Add(-time.Minute).Format(time.RFC3339)}},
	}
	for key, value := range values {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	price, _ := numeric(result.Value["price"])
	if err != nil || price != 110 {
		t.Fatal(price, err)
	}
}

func TestResearchQuoteKeepsNewerFallbackBars(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { return mockResponse(yahooFixture()), nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	series := M{"t": []int64{time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}}
	if err := s.app.Cache.SetShared(ctx, "ohlcv:v1:US:NVDA:1d", series, time.Hour); err != nil {
		t.Fatal(err)
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	if err != nil || len(core.Array(result.Value["bars"])) != 24 {
		t.Fatal(len(core.Array(result.Value["bars"])), err)
	}
}

func TestResearchQuoteStoppedSparkIsStale(t *testing.T) {
	for _, stamp := range []string{"slot", "fetchedAt"} {
		t.Run(stamp, func(t *testing.T) {
			s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("stopped quote called upstream"); return nil, nil })
			ctx := core.WithUser(context.Background(), core.User{ID: "u"})
			old := time.Now().Add(-5 * time.Hour)
			snapshot := M{"NVDA": M{"timestamp": []any{old.Unix()}, "close": []any{105}}, "fetchedAt": old.Format(time.RFC3339)}
			if stamp == "slot" {
				snapshot["slot"] = old.UnixMilli()
				snapshot["fetchedAt"] = nowISO()
			}
			if err := s.app.Cache.SetShared(ctx, "public:scheduled:v1:spark:NVDA:1d", snapshot, time.Hour); err != nil {
				t.Fatal(err)
			}
			if err := s.app.Cache.SetShared(ctx, "ohlcv:v1:stopped", true, time.Hour); err != nil {
				t.Fatal(err)
			}
			result, err := s.loadDailyQuote(ctx, "NVDA")
			if err != nil || !result.Stale || result.Value["stale"] != true || result.Value["status"] == "quote" {
				t.Fatal(result, err)
			}
		})
	}
}

func TestResearchWatchlistRateLimitStopsAfterOneCall(t *testing.T) {
	var calls atomic.Int32
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		response := mockResponse(`{}`)
		response.StatusCode = http.StatusTooManyRequests
		return response, nil
	})
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	symbols := []string{"AAPL", "MSFT", "NVDA", "AMZN", "GOOG", "META", "TSLA", "AMD", "INTC", "NFLX", "AVGO", "ORCL"}
	for _, symbol := range symbols {
		series := M{"t": []int64{time.Now().Add(-24 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}}
		if err := s.app.Cache.SetShared(ctx, "ohlcv:v1:US:"+symbol+":1d", series, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	mc := marketContext{feed: market.New(s.app), now: time.Now(), quote: func(ctx context.Context, ticker string) (M, error) {
		result, err := s.loadDailyQuote(ctx, ticker)
		return result.Value, err
	}}
	block := mc.block(ctx, symbols)
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", calls.Load())
	}
	if stopped, err := s.app.Cache.Get(ctx, "ohlcv:v1:stopped", nil); err != nil || !stopped {
		t.Fatal(stopped, err)
	}
	rows := core.Array(block["watchlist"])
	if len(rows) != 12 {
		t.Fatal(len(rows))
	}
	for _, raw := range rows {
		if row := core.Object(raw); row["status"] != "daily" || row["last"] != float64(102) {
			t.Fatal(row)
		}
	}
}

func TestResearchWatchlistColdQuotesWaitForSharedPace(t *testing.T) {
	var calls atomic.Int32
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return mockResponse(yahooFixture()), nil
	})
	s.app.Env["OHLCV_REQUEST_INTERVAL"] = "10ms"
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	mc := marketContext{feed: market.New(s.app), now: time.Now(), quote: func(ctx context.Context, ticker string) (M, error) {
		result, err := s.loadDailyQuote(ctx, ticker)
		return result.Value, err
	}}
	rows := core.Array(mc.block(ctx, []string{"AAPL", "MSFT", "NVDA"})["watchlist"])
	for _, raw := range rows {
		if row := core.Object(raw); row["status"] != "quote" || row["last"] == nil {
			t.Fatal(row)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestResearchQuoteEqualTimestampPrefersNewerSpark(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("fresh spark fetched upstream"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	now := time.Now().Truncate(time.Second)
	asOf := now.Add(-time.Minute)
	for key, value := range map[string]any{
		"ohlcv:v1:US:NVDA:1d":               M{"t": []int64{now.Add(-24 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{103}, "l": []float64{99}, "c": []float64{102}, "v": []float64{10}},
		"public:scheduled:v1:spark:NVDA:1d": M{"NVDA": M{"timestamp": []any{asOf.Unix()}, "close": []any{106}}, "fetchedAt": now.Format(time.RFC3339)},
		"data:research:yahoo:daily:v1:NVDA": M{"at": now.Add(-3 * time.Minute).UnixMilli(), "value": M{"price": 105, "asOf": asOf.Format(time.RFC3339), "fetchedAt": now.Add(-3 * time.Minute).Format(time.RFC3339)}},
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	if err != nil || result.Value["price"] != float64(106) || result.Stale || result.Value["stale"] != false {
		t.Fatal(result, err)
	}
}

func TestResearchQuoteDailyAsOfBeatsEarlierSameDaySpark(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("stopped quote fetched upstream")
		return nil, nil
	})
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	session := time.Now().In(chartNewYork).AddDate(0, 0, -1)
	now := time.Date(session.Year(), session.Month(), session.Day(), 17, 0, 0, 0, chartNewYork)
	asOf := now.Add(-time.Hour).Format(time.RFC3339)
	for key, value := range map[string]any{
		"ohlcv:v1:US:NVDA:1d":               M{"t": []int64{now.Add(-8 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{111}, "l": []float64{99}, "c": []float64{110}, "v": []float64{10}, "asOf": asOf, "updatedAt": now.Format(time.RFC3339)},
		"public:scheduled:v1:spark:NVDA:1d": M{"NVDA": M{"timestamp": []any{now.Add(-4 * time.Hour).Unix()}, "close": []any{105}}, "fetchedAt": now.Add(-4 * time.Hour).Format(time.RFC3339)},
		"ohlcv:v1:stopped":                  true,
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	if err != nil || result.Value["price"] != float64(110) || result.Value["status"] != "daily" || result.Value["asOf"] != asOf || !result.Stale {
		t.Fatal(result, err)
	}
}

func TestResearchQuoteDailyAsOfMustMatchLastBarSession(t *testing.T) {
	s, _ := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("stored quote fetched upstream"); return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	now := time.Now().Truncate(time.Second)
	for key, value := range map[string]any{
		"ohlcv:v1:US:NVDA:1d":               M{"t": []int64{now.Add(-48 * time.Hour).Unix()}, "o": []float64{100}, "h": []float64{111}, "l": []float64{99}, "c": []float64{110}, "v": []float64{10}, "asOf": now.Add(-5 * time.Minute).Format(time.RFC3339), "updatedAt": now.Format(time.RFC3339)},
		"public:scheduled:v1:spark:NVDA:1d": M{"NVDA": M{"timestamp": []any{now.Add(-10 * time.Minute).Unix()}, "close": []any{105}}, "fetchedAt": now.Format(time.RFC3339)},
		"ohlcv:v1:stopped":                  true,
	} {
		if err := s.app.Cache.SetShared(ctx, key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.loadDailyQuote(ctx, "NVDA")
	if err != nil || result.Value["price"] != float64(105) || result.Value["status"] != "quote" {
		t.Fatal(result, err)
	}
}
