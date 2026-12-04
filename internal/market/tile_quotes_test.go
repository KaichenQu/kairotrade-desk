package market

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func watchlistTileTickers(t *testing.T) []string {
	t.Helper()
	// section returns the text between start and the closing "\n};" of the table that begins at start.
	section := func(file, start string) string {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(data), start)
		if !ok {
			t.Fatalf("%s: marker %q not found", file, start)
		}
		body, _, ok := strings.Cut(rest, "\n};")
		if !ok {
			t.Fatalf("%s: table after %q has no closing %q", file, start, "\n};")
		}
		return body
	}
	sectors := section("../../web/src/lib/sectors.ts", "export const SECTORS = {")
	tickers := []string{}
	for _, m := range regexp.MustCompile(`(?:NASDAQ|NYSE|AMEX|CBOE):([A-Z0-9.]+)`).FindAllStringSubmatch(sectors, -1) {
		tickers = append(tickers, m[1])
	}
	futures := section("../../web/src/lib/futuresContracts.ts", "export const DESK_FUTURES")
	for _, m := range regexp.MustCompile(`q: '([^']+)'`).FindAllStringSubmatch(futures, -1) {
		tickers = append(tickers, m[1])
	}
	return tickers
}

func TestTileQuoteUniverseSyncAndRateLimit(t *testing.T) {
	calls := 0
	s, _ := testService(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("blocked", 429), nil })
	ids := s.quoteIDs(context.Background())
	tiles := watchlistTileTickers(t)
	if len(tileQuoteUniverse) != len(tiles) {
		t.Fatal("tile list drift", len(tileQuoteUniverse), len(tiles))
	}
	for _, ticker := range tileQuoteUniverse {
		if !slices.Contains(tiles, ticker) {
			t.Error("scheduled tile is not rendered", ticker)
		}
	}
	for _, ticker := range tiles {
		if !slices.Contains(ids, ticker) || !slices.Contains(quoteDefaults(), ticker) {
			t.Errorf("tile %s is not a default quote", ticker)
		}
	}
	for _, p := range s.publicProviders() {
		if p.Kind() == kindQuote {
			s.syncYahooPass(context.Background(), publicSlot(s.now()), p)
			s.syncYahooPass(context.Background(), publicSlot(s.now()), p)
		}
	}
	if calls != 1 {
		t.Fatalf("rate-limited tile pass made %d calls", calls)
	}
}

func TestQuoteUsesStoredDailyCloseWithoutUpstream(t *testing.T) {
	calls := 0
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		calls++
		t.Error("cache-only read contacted upstream")
		return nil, nil
	})
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	asOf := iso(now.Add(-18 * time.Hour))
	series := ohlcvSeries{T: []int64{now.Add(-42 * time.Hour).Unix(), now.Add(-18 * time.Hour).Unix()}, O: []float64{100, 110}, H: []float64{100, 110}, L: []float64{100, 110}, C: []float64{100, 110}, V: []float64{1, 1}, AsOf: asOf, UpdatedAt: iso(now.Add(-17 * time.Hour))}
	// Provider metadata can be newer than the last accepted daily bar.
	series.AsOf = iso(now)
	_ = s.store().SetShared(context.Background(), dailyKey("ANET"), series, ohlcvTTL)
	_, v := request(t, mux, "/api/quotes?symbols=ANET,ZZUNSTORED")
	q := obj(obj(v["quotes"])["ANET"])
	if n(q["price"]) != 110 || n(q["prevClose"]) != 100 || n(q["changePct"]) != 10 || q["asOf"] != asOf || q["stale"] != true {
		t.Fatal(q)
	}
	if obj(v["quotes"])["ZZUNSTORED"] != nil || !slices.Contains(arr(v["pending"]), any("ZZUNSTORED")) || !slices.Contains(arr(v["pending"]), any("ANET")) || calls != 0 {
		t.Fatal(v, calls)
	}
	if hit, _ := s.store().Get(context.Background(), publicKey("registry", kindQuote), nil); hit {
		t.Fatal("anonymous fallback registered interest")
	}
	// A real quote snapshot always takes precedence over the daily fallback.
	_ = s.store().SetShared(context.Background(), publicKey(kindQuote, "ANET"), M{"price": 115, "prevClose": 100, "changePct": 15, "slot": publicSlot(now)}, publicSnapshotTTL)
	_, v = request(t, mux, "/api/quotes?symbols=ANET")
	if n(obj(obj(v["quotes"])["ANET"])["price"]) != 115 {
		t.Fatal(v)
	}
}

func TestTileQuoteFillBudgetAndStorage(t *testing.T) {
	calls := 0
	var now *time.Time
	s, redis, clock := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		*now = now.Add(5 * time.Second)
		return jsonResponse(quoteValue()), nil
	})
	now = clock
	ctx := context.Background()
	p := publicProvider{kindQuote, publicSnapshotTTL, s.quoteIDs, s.fetchQuote, nil}
	ids := s.quoteIDs(ctx)
	slot := publicSlot(*now)
	passes := 0
	for calls < len(ids) {
		started, before := *now, calls
		s.syncYahooPass(ctx, slot, p)
		if calls == before || calls-before > 5 {
			t.Fatal("unexpected pass capacity", calls-before)
		}
		passes++
		*now = started.Add(time.Minute)
		redis.FastForward(time.Minute)
	}
	if passes != (len(ids)+4)/5 {
		t.Fatal("first-fill passes", passes, len(ids))
	}
	old := append(slices.Clone(defaultPublicSymbols), quoteScheduled()...)
	added, keys, bytes := 0, 0, 0
	for _, ticker := range ids {
		if slices.Contains(old, ticker) {
			continue
		}
		added++
		for _, suffix := range []string{"", ":attempt"} {
			key := physicalCacheKey(publicKey(kindQuote, ticker) + suffix)
			value, err := redis.Get(key)
			if err != nil {
				t.Fatal(err)
			}
			keys++
			bytes += len(key) + len(value)
		}
	}
	t.Logf("tiles=%d before=%d after=%d added=%d requests=%d passes=%d added_keys=%d encoded_key_value_bytes=%d", len(watchlistTileTickers(t)), len(ids)-added, len(ids), added, calls, passes, keys, bytes)
}
