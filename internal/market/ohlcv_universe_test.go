package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestOHLCVLeadersHomePriorityAndDailyPass(t *testing.T) {
	var calls []string
	var s *Service
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("range") != "1y" {
			t.Fatal(r.URL)
		}
		calls = append(calls, strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/"))
		return jsonResponse(dailyChart(s.now().Unix())), nil
	})
	ctx := context.Background()
	tickers := s.dailyTickers(ctx)
	home := homeDailyUniverse()
	if !slices.Equal(tickers[:len(home)], home) {
		t.Fatal("home priority", tickers[:len(home)])
	}
	leaders := []string{}
	for _, ticker := range leaderTickers() {
		if !slices.Contains(tickers, ticker) || !StoredTicker(ticker) {
			t.Fatal("missing leader", ticker)
		}
		if !slices.Contains(dailyUniverse, ticker) && !slices.Contains(home, ticker) {
			leaders = append(leaders, ticker)
		}
	}
	if len(leaders) == 0 {
		t.Fatal("no widened universe")
	}
	sharedDaily(t, s, "backfill:universe", leaders[:3])
	s.syncDailyOHLCV(ctx)
	if !slices.Equal(calls, leaders[:3]) {
		t.Fatal(calls)
	}
	for _, ticker := range calls {
		if len(s.DailyBars(ctx, ticker, 300)) == 0 {
			t.Fatal("leader missing stored bars", ticker)
		}
	}
	if StoredTicker("ZZTEST") {
		t.Fatal("unknown ticker")
	}
	_ = now
}

func TestOHLCVOwnerWatchlistRetentionRefreshAndCaps(t *testing.T) {
	var s *Service
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	ctx := context.Background()
	calls := 0
	fail := false
	rows := [][2]string{{"ZZOWNER", "NASDAQ"}, {"MNQ1!", "CME_MINI"}, {"ZZF1!", "CME_MINI"}, {"bad", "US"}, {"X", "UNKNOWN"}, {"ZZOWNER", "NASDAQ"}}
	for i := range 60 {
		rows = append(rows, [2]string{fmt.Sprint("ZZ", i), "US"})
	}
	s.SetOHLCVWatchlist(func(context.Context) ([][2]string, error) {
		calls++
		if fail {
			return nil, errors.New("offline")
		}
		return rows, nil
	})
	token, _, _ := s.store().Acquire(ctx, seriesLock, time.Minute)
	s.syncSeriesOHLCV(ctx)
	if calls != 0 {
		t.Fatal("watchlist ignored lease")
	}
	_ = s.store().Release(ctx, seriesLock, token)
	s.syncSeriesOHLCV(ctx)
	kept := s.ownerOHLCVWatchlist(ctx)
	if calls != 1 || len(kept) > 50 || len(kept) != 47 {
		t.Fatal("validation and cap", calls, len(kept))
	}
	if !slices.Contains(s.dailyTickers(ctx), "ZZOWNER") || slices.Contains(s.dailyTickers(ctx), "ZZ59") || !s.scheduledSeries(ctx, "CME_MINI:ZZF1!:15m") {
		t.Fatal("watchlist universe", kept)
	}
	// The 534 tile series follow the capped set and are not counted here.
	if len(withoutTiles(s.seriesIDs(ctx))) != 20 {
		t.Fatal("duplicate root", withoutTiles(s.seriesIDs(ctx)))
	}
	s.syncSeriesOHLCV(ctx)
	if calls != 1 {
		t.Fatal("refetched inside 12h")
	}
	fail = true
	*now = now.Add(12 * time.Hour)
	redis.FastForward(12 * time.Hour)
	s.syncSeriesOHLCV(ctx)
	if calls != 2 || !slices.Equal(s.ownerOHLCVWatchlist(ctx), kept) {
		t.Fatal("failed lookup lost list")
	}
	// A second process reads the persisted list without an accounts hook.
	other := New(&core.App{Cache: s.app.Cache, Env: s.app.Env, Client: s.app.Client})
	if !slices.Equal(other.ownerOHLCVWatchlist(ctx), kept) {
		t.Fatal("list not shared")
	}
	fail = false
	rows = nil
	*now = now.Add(12 * time.Hour)
	s.syncSeriesOHLCV(ctx)
	if len(s.ownerOHLCVWatchlist(ctx)) != 0 {
		t.Fatal("empty successful list retained stale rows")
	}
	roots := [][2]string{}
	for i := range 70 {
		roots = append(roots, [2]string{fmt.Sprint("ZZ", i, "1!"), "CME_MINI"})
	}
	sharedDaily(t, s, "index", ohlcvIndex{"watchlist": seriesEntry{Watchlist: roots, VerifiedRoots: rootNames(roots)}})
	// The cap covers the futures and owner set; the tile series follow it uncapped.
	ids := withoutTiles(s.seriesIDs(ctx))
	if len(ids) != 48 || len(s.ownerOHLCVWatchlist(ctx)) != 50 || !slices.Contains(ids, "CME_MINI:MES1!:5m") || slices.Contains(ids, "CME_MINI:ZZ491!:5m") {
		t.Fatal("sidecar cap", len(ids))
	}
	registered := []string{}
	for i := range 500 {
		registered = append(registered, fmt.Sprintf("US:ZZREG%d:1d", i))
	}
	_ = s.store().SetShared(ctx, publicKey("registry", kindBars), registered, publicRegistryTTL)
	daily := s.dailyTickers(ctx)
	if len(daily) != 400 || daily[0] != "NVDA" || slices.Contains(daily, "ZZREG499") {
		t.Fatal("daily cap", len(daily))
	}
}

func TestOHLCVSlowFeedResumesLongerTimeframes(t *testing.T) {
	t.Parallel() // its own store and clock; the heavy tile tests overlap
	var s *Service
	counts := map[string]int{}
	s, _, now := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		counts[q.Get("exchange")+":"+q.Get("symbol")+":"+q.Get("interval")]++
		return jsonResponse(M{"bars": []any{seriesBar(s.now(), 102)}}), nil
	})
	base := time.Date(2026, 10, 26, 10, 0, 0, 0, marketLocation)
	*now = base
	s.app.Env["OHLCV_FEED_INTERVAL"] = "7s"
	rows := [][2]string{}
	for i := range 8 {
		rows = append(rows, [2]string{fmt.Sprint("ZZ", i, "1!"), "CME_MINI"})
	}
	ctx := context.Background()
	index := ohlcvIndex{"watchlist": seriesEntry{Watchlist: rows, VerifiedRoots: rootNames(rows)}}
	sharedDaily(t, s, "index", index)
	// The tile series are lower priority and do not change what this test starves or feeds.
	ids := withoutTiles(s.seriesIDs(ctx))
	if len(ids) != 48 {
		t.Fatal(len(ids))
	}
	old := mergeSeries(ohlcvSeries{}, M{"bars": []any{seriesBar(base, 101)}, "source": "TradingView"}, 600, base.Add(-2*time.Hour), false)
	for _, id := range ids {
		sharedDaily(t, s, id, old)
		index[id] = seriesEntry{At: old.UpdatedAt, LastT: base.Unix(), N: 1}
	}
	sharedDaily(t, s, "index", index)
	for minute := range 180 {
		*now = base.Add(time.Duration(minute) * time.Minute)
		s.syncSeriesOHLCV(ctx)
	}
	index = s.seriesIndex(ctx)
	for _, id := range ids {
		if counts[id] < 2 {
			t.Fatal("starved series", id, index[id])
		}
	}
}

func rootNames(rows [][2]string) []string {
	roots := []string{}
	for _, row := range rows {
		if watchlistFuture(row) {
			roots = append(roots, row[1]+":"+row[0])
		}
	}
	return roots
}

func TestOHLCVUnlistedTickerServedOnDemand(t *testing.T) {
	var s *Service
	s, _, _ = dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(dailyChart(s.now().Add(-24 * time.Hour).Unix())), nil
	})
	ctx := context.Background()
	_, pending, _ := s.longDailyDue(ctx)
	if slices.Contains(s.dailyTickers(ctx), "ZZNEW") || slices.Contains(pending, "ZZNEW") {
		t.Fatal("unlisted ticker already scheduled or pre-warmed")
	}
	mux := http.NewServeMux()
	s.Register(mux)
	target := "/api/bars?symbol=ZZNEW&exchange=US&interval=1d&nBars=100"
	if code, v := signedInRequest(t, mux, target); code != 503 || v["code"] != "SNAPSHOT_PENDING" {
		t.Fatal(code, v)
	}
	s.runKick(core.WithUser(ctx, core.User{ID: "alice"}), <-s.kicks)
	if code, v := signedInRequest(t, mux, target); code != 200 || len(arr(v["bars"])) != 1 {
		t.Fatal("signed-in on-demand read", code, v)
	}
	if !slices.Contains(s.dailyTickers(ctx), "ZZNEW") {
		t.Fatal("signed-in interest did not join the daily store")
	}
}

// A stored five-year snapshot stays readable to anonymous users.
func TestOHLCVAnonymousLongReadKeepsStoredHistory(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("read reached upstream")
		return nil, nil
	})
	ctx := context.Background()
	now := s.now()
	long := M{"bars": []any{seriesBar(now.Add(-700*24*time.Hour), 101), seriesBar(now.Add(-24*time.Hour), 102)}, "source": "Yahoo Finance", "asOf": iso(now.Add(-24 * time.Hour)), "fetchedAt": iso(now)}
	if err := s.store().SetShared(ctx, longDailyKey("SOUN"), long, longDailyTTL); err != nil {
		t.Fatal(err)
	}
	if err := s.saveDaily(ctx, "SOUN", M{"bars": []any{seriesBar(now.Add(-24*time.Hour), 102)}, "source": "Yahoo Finance", "asOf": iso(now.Add(-24 * time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if code, v := request(t, mux, "/api/bars?symbol=SOUN&exchange=US&interval=1d&nBars=300"); code != 200 || len(arr(v["bars"])) != 2 {
		t.Fatal("anonymous long history lost", code, v)
	}
}

func TestOHLCVAnonymousColdReadNeverFetchesOrWrites(t *testing.T) {
	calls := 0
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("unexpected", 500), nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	before := redis.Keys()
	for _, count := range []string{"100", "300", "1000"} {
		if code, v := request(t, mux, "/api/bars?symbol=SOUN&exchange=US&interval=1d&nBars="+count); code != 503 || v["code"] != "SNAPSHOT_PENDING" {
			t.Fatal(count, code, v)
		}
	}
	if calls != 0 || !slices.Equal(redis.Keys(), before) {
		t.Fatal("anonymous cold read reached upstream or wrote keys", calls, redis.Keys())
	}
}
