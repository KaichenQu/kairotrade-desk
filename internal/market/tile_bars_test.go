package market

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func storedBars(s *Service, close float64) ohlcvSeries {
	series := ohlcvSeries{Source: "Yahoo Finance", UpdatedAt: iso(s.now()), AsOf: iso(s.now())}
	for i := range 300 {
		series.T = append(series.T, s.now().Add(time.Duration(i-300)*24*time.Hour).Unix())
		series.O = append(series.O, close)
		series.H = append(series.H, close+1)
		series.L = append(series.L, close-1)
		series.C = append(series.C, close)
		series.V = append(series.V, 100)
	}
	return series
}

func tileFile(t *testing.T, file, start string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), start)
	if !ok {
		t.Fatal(file, start)
	}
	body, _, _ := strings.Cut(rest, "\n};")
	return body
}

// Every tile is clickable signed out with its own exchange, and an anonymous read can only ever see the store.
func TestAnonymousTilesReadTheStore(t *testing.T) {
	calls := 0
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	ctx := context.Background()
	scheduled := s.dailyTickers(ctx)
	tiles := regexp.MustCompile(`([A-Z_]+):([A-Z0-9.]+)`).FindAllStringSubmatch(tileFile(t, "../../web/src/lib/sectors.ts", "export const SECTORS = {"), -1)
	if len(tiles) < 178 {
		t.Fatal("sector table not read", len(tiles))
	}
	for _, tile := range tiles {
		sharedDaily(t, s, "US:"+tile[2]+":1d", storedBars(s, 123))
	}
	futures := regexp.MustCompile(`s: '([^']+)', e: '([^']+)'`).FindAllStringSubmatch(tileFile(t, "../../web/src/lib/futuresContracts.ts", "export const DESK_FUTURES"), -1)
	if len(futures) != 4 {
		t.Fatal("futures table not read", futures)
	}
	for _, future := range futures {
		sharedDaily(t, s, future[2]+":"+future[1]+":5m", storedBars(s, 55))
	}
	before := redis.Keys()
	for _, tile := range tiles {
		exchange, ticker := tile[1], tile[2]
		if !slices.Contains(scheduled, ticker) {
			t.Errorf("%s: tile is not scheduled, so the store never fills it", ticker)
		}
		code, v := request(t, mux, "/api/bars?symbol="+ticker+"&exchange="+exchange+"&interval=1d&nBars=300")
		bars := arr(v["bars"])
		if code != 200 || len(bars) != 300 || n(obj(bars[299])["close"]) != 123 || v["partial"] != false {
			t.Errorf("%s:%s: %d %v", exchange, ticker, code, v["code"])
		}
	}
	for _, future := range futures {
		id := future[2] + ":" + future[1] + ":5m"
		if !defaultSeries(id) {
			t.Errorf("%s is not a default series", id)
		}
		code, v := request(t, mux, "/api/bars?symbol="+url.QueryEscape(future[1])+"&exchange="+future[2]+"&interval=5m&nBars=300")
		if code != 200 || len(arr(v["bars"])) != 300 {
			t.Errorf("%s: %d %v", id, code, v["code"])
		}
	}
	if calls != 0 || len(s.kicks) != 0 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("anonymous tile read reached upstream, kicked or wrote", calls, len(s.kicks), redis.Keys())
	}
}

// Nothing stored, or a market the US store does not hold, never borrows another series; nothing fills these for a guest,
// so the answer is the sign-in state.
func TestListedDailyFallbackNeverInventsBars(t *testing.T) {
	calls := 0
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	sharedDaily(t, s, "US:600000:1d", storedBars(s, 7))
	sharedDaily(t, s, "US:ZZETF:1d", storedBars(s, 7))
	for _, path := range []string{
		"symbol=ZZNONE&exchange=NASDAQ&interval=1d", // not in the store
		"symbol=600000&exchange=SSE&interval=1d",    // another market with the same code
		"symbol=ZZETF&exchange=AMEX&interval=1h",    // the store holds daily bars only
	} {
		code, v := request(t, mux, "/api/bars?nBars=300&"+path)
		if code != 401 || v["code"] != "AUTH_REQUIRED" || v["bars"] != nil {
			t.Error(path, code, v)
		}
	}
	if calls != 0 {
		t.Fatal("anonymous read reached upstream", calls)
	}
}

// Every 今日精选 tile keeps a refreshed daily chart beside its quote, and the schedule stays under its cap.
func TestEverySectorTickerIsInDailyTickers(t *testing.T) {
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) { return htmlResponse("unexpected", 500), nil })
	scheduled := s.dailyTickers(context.Background())
	tiles := regexp.MustCompile(`([A-Z_]+):([A-Z0-9.]+)`).FindAllStringSubmatch(tileFile(t, "../../web/src/lib/sectors.ts", "export const SECTORS = {"), -1)
	if len(tiles) < 178 {
		t.Fatal("sector table not read", len(tiles))
	}
	for _, tile := range tiles {
		if !slices.Contains(scheduled, tile[2]) {
			t.Errorf("%s is not in dailyTickers", tile[2])
		}
	}
	if len(scheduled) >= maxDailyTickers {
		t.Errorf("daily schedule %d reached the cap %d", len(scheduled), maxDailyTickers)
	}
}

func longBars(s *Service, count, from int) M {
	bars := []any{}
	for i := count; i > 0; i-- {
		bars = append(bars, seriesBar(s.now().Add(-time.Duration(from+i)*24*time.Hour), 55))
	}
	return M{"bars": bars, "source": "Yahoo Finance", "asOf": iso(s.now()), "fetchedAt": iso(s.now())}
}

func newFallbackFixture(t *testing.T) (*Service, http.Handler) {
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) { return htmlResponse("unexpected", 500), nil })
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}

// A store ticker's five-year snapshot is merged into the fallback answer, anonymous or not.
func TestListedDailyFallbackMergesLongSnapshotForStoreTicker(t *testing.T) {
	s, mux := newFallbackFixture(t)
	sharedDaily(t, s, "US:AAPL:1d", storedBars(s, 7))
	if err := s.store().SetShared(context.Background(), longDailyKey("AAPL"), longBars(s, 300, 400), longDailyTTL); err != nil {
		t.Fatal(err)
	}
	code, v := request(t, mux, "/api/bars?symbol=AAPL&exchange=NASDAQ&interval=1d&nBars=500")
	if code != 200 || len(arr(v["bars"])) != 500 || v["partial"] != false {
		t.Fatal(code, len(arr(v["bars"])), v["partial"])
	}
}

// An anonymous read of a ticker outside the store never sees long history, even when a snapshot exists.
func TestListedDailyFallbackHidesLongSnapshotOfNonStoreTickerFromAnonymous(t *testing.T) {
	s, mux := newFallbackFixture(t)
	sharedDaily(t, s, "US:ZZNONE:1d", storedBars(s, 7))
	if err := s.store().SetShared(context.Background(), longDailyKey("ZZNONE"), longBars(s, 300, 400), longDailyTTL); err != nil {
		t.Fatal(err)
	}
	code, v := request(t, mux, "/api/bars?symbol=ZZNONE&exchange=NASDAQ&interval=1d&nBars=500")
	if code != 200 || len(arr(v["bars"])) != 300 || v["partial"] != true {
		t.Fatal("anonymous read saw long history", code, len(arr(v["bars"])))
	}
}

// ARCA and BATS list the same US tickers the daily store keeps under US:<ticker>:1d (the watchlist schedules their
// daily rows), so they share the session list on purpose: a listing with no snapshot of its own reads the store's
// bars, and a store session newer than its own snapshot is merged in, as for NASDAQ and NYSE.
func TestListedDailyFallbackServesArcaAndBatsListings(t *testing.T) {
	s, mux := newFallbackFixture(t)
	for _, listing := range [][2]string{{"ARCA", "SPY"}, {"BATS", "IBIT"}} {
		sharedDaily(t, s, "US:"+listing[1]+":1d", storedBars(s, 7))
		code, v := request(t, mux, "/api/bars?symbol="+listing[1]+"&exchange="+listing[0]+"&interval=1d&nBars=100")
		bars := arr(v["bars"])
		if code != 200 || len(bars) != 100 || n(obj(bars[99])["close"]) != 7 {
			t.Error(listing, code, len(bars), v["code"])
		}
	}
	sharedDaily(t, s, "US:XLK:1d", storedBars(s, 7))
	own := M{"bars": []any{seriesBar(s.now().Add(-5*24*time.Hour), 999)}, "source": "TradingView", "asOf": iso(s.now().Add(-5 * 24 * time.Hour)), "fetchedAt": iso(s.now()), "slot": publicSlot(s.now())}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "ARCA:XLK:1d"), own, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, v := request(t, mux, "/api/bars?symbol=XLK&exchange=ARCA&interval=1d&nBars=100")
	bars := arr(v["bars"])
	if code != 200 || len(bars) != 100 || n(obj(bars[99])["close"]) != 7 {
		t.Fatal("an older ARCA snapshot kept the store's newer sessions out", code, len(bars))
	}
}

// A snapshot keyed by the exchange is the user's own and wins over the shared store.
func TestListedDailyFallbackPrefersExchangeSnapshot(t *testing.T) {
	s, mux := newFallbackFixture(t)
	sharedDaily(t, s, "US:AAPL:1d", storedBars(s, 7))
	own := M{"bars": []any{seriesBar(s.now().Add(-24*time.Hour), 999)}, "source": "TradingView", "asOf": iso(s.now()), "fetchedAt": iso(s.now()), "slot": publicSlot(s.now())}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:AAPL:1d"), own, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, v := request(t, mux, "/api/bars?symbol=AAPL&exchange=NASDAQ&interval=1d&nBars=100")
	bars := arr(v["bars"])
	if code != 200 || len(bars) != 1 || n(obj(bars[0])["close"]) != 999 {
		t.Fatal(code, len(bars), v["source"])
	}
}

// A signed-in store answer that queued a fresher snapshot says when to read again; anonymous answers say nothing.
func TestStoredAnswerCarriesRetryOnlyWhenKicked(t *testing.T) {
	for _, target := range []string{
		"/api/bars?symbol=AAPL&exchange=NASDAQ&interval=1d&nBars=300",
		"/api/bars?symbol=AAPL&exchange=US&interval=1d&nBars=500",
	} {
		s, mux := newFallbackFixture(t)
		sharedDaily(t, s, "US:AAPL:1d", storedBars(s, 7))
		if code, v := request(t, mux, target); code != 200 || v["retryAfterSeconds"] != nil {
			t.Fatal("anonymous", target, code, v["retryAfterSeconds"])
		}
		if code, v := signedInRequest(t, mux, target); code != 200 || n(v["retryAfterSeconds"]) != 5 || len(arr(v["bars"])) == 0 {
			t.Fatal("signed in", target, code, v["retryAfterSeconds"])
		}
	}
}
