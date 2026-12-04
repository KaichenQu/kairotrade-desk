package market

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTileObservationFitsTwelveHourCadence(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC) // Monday noon ET
	s.now = func() time.Time { return now }
	old := time.Date(2026, 10, 30, 19, 0, 0, 0, time.UTC)
	series := ohlcvSeries{T: []int64{old.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(old), UpdatedAt: iso(now), Source: "TradingView"}
	sharedDaily(t, s, "NASDAQ:NVDA:1h", series)
	code, value := signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1h&nBars=1")
	if code != 200 || value["stale"] != false || value["fetchedAt"] != iso(now) {
		t.Fatal("latest completed tile session marked stale", code, value)
	}
}

func TestTileSessionAgeUsesFetchTimeAndCacheAge(t *testing.T) {
	mondayFetch := time.Date(2026, 11, 2, 14, 0, 0, 0, time.UTC)   // Monday 09:00 ET
	mondayEvening := time.Date(2026, 11, 3, 1, 45, 0, 0, time.UTC) // Monday 20:45 ET
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		asOf    time.Time
		fetched time.Time
		stale   bool
	}{
		{"latest session fetched before evening pass", friday, mondayFetch, false},
		{"older session already stale at fetch", friday.AddDate(0, 0, -1), mondayFetch, true},
		{"failed pass exceeds cache age", friday, mondayEvening.Add(-25 * time.Hour), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, mux := newFallbackFixture(t)
			s.now = func() time.Time { return mondayEvening }
			series := ohlcvSeries{T: []int64{tc.asOf.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(tc.asOf), UpdatedAt: iso(tc.fetched), Source: "TradingView"}
			sharedDaily(t, s, "NASDAQ:NVDA:5m", series)
			code, value := signedRequest(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=5m&nBars=1")
			if code != 200 || value["stale"] != tc.stale {
				t.Fatal("tile freshness", code, value)
			}
		})
	}
}

func TestHoursOldGlobexQuoteFitsTwelveHourCadence(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	quote := M{"price": 7644.5, "prevClose": 7600, "changePct": 0.5, "asOf": iso(now.Add(-7 * time.Hour)), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "MES=F"), quote, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, values := request(t, mux, "/api/quotes?symbols=MES%3DF")
	if got := obj(obj(values["quotes"])["MES=F"])["stale"]; got != false {
		t.Fatal("hours-old Globex quote exceeded its session window", got, values)
	}
}

func TestLatestCompletedEquityQuoteRemainsFreshOutsideSession(t *testing.T) {
	s, mux := newFallbackFixture(t)
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	for _, now := range []time.Time{time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC), time.Date(2026, 11, 2, 7, 0, 0, 0, time.UTC)} {
		s.now = func() time.Time { return now }
		quote := M{"price": 204, "prevClose": 200, "changePct": 2, "asOf": iso(friday), "fetchedAt": iso(now), "slot": publicSlot(now)}
		if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "NVDA"), quote, time.Hour); err != nil {
			t.Fatal(err)
		}
		_, values := request(t, mux, "/api/quotes?symbols=NVDA")
		if got := obj(obj(values["quotes"])["NVDA"])["stale"]; got != false {
			t.Fatal("latest completed equity quote became stale", now, got)
		}
	}
}

func TestIntradaySparkUsesObservationAgeDuringSession(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	snapshot := M{"NVDA": M{"timestamp": []any{friday.Unix()}, "close": []any{204}}, "fetchedAt": iso(now), "slot": publicSlot(now, sparkCadence(now, "1d"))}
	if err := s.store().SetShared(context.Background(), publicKey(kindSpark, "NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, value := request(t, mux, "/api/spark?symbols=NVDA&range=1d")
	if obj(value["_snapshot"])["stale"] != false || obj(value["NVDA"])["stale"] != true {
		t.Fatal("old spark appeared fresh during trading", value)
	}
	s.now = func() time.Time { return time.Date(2026, 11, 2, 7, 0, 0, 0, time.UTC) }
	snapshot["slot"] = publicSlot(s.now(), sparkCadence(s.now(), "1d"))
	if err := s.store().SetShared(context.Background(), publicKey(kindSpark, "NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, value = request(t, mux, "/api/spark?symbols=NVDA&range=1d")
	if obj(value["_snapshot"])["stale"] != false || obj(value["NVDA"])["stale"] != false {
		t.Fatal("latest completed session spark became stale overnight", value)
	}
}

func TestResearchIntradaySparkUsesObservationAge(t *testing.T) {
	s, _ := newFallbackFixture(t)
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		now   time.Time
		stale bool
	}{
		{time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC), true},
		{time.Date(2026, 11, 2, 7, 0, 0, 0, time.UTC), false},
	} {
		s.now = func() time.Time { return tc.now }
		snapshot := M{"NVDA": M{"timestamp": []any{friday.Unix()}, "close": []any{204}}, "fetchedAt": iso(tc.now), "slot": publicSlot(tc.now, sparkCadence(tc.now, "1d"))}
		if err := s.store().SetShared(context.Background(), publicKey(kindSpark, "NVDA:1d"), snapshot, time.Hour); err != nil {
			t.Fatal(err)
		}
		if got := s.IntradaySpark(context.Background(), "NVDA")["stale"]; got != tc.stale {
			t.Fatal("research spark stale differs from market observation", tc.now, got)
		}
	}
}

func TestDefaultFuturesBarsUseGlobexObservationAge(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC) // Sunday 18:30 ET
	s.now = func() time.Time { return now }
	for _, root := range futuresSeries {
		exchange, symbol, _ := strings.Cut(root, ":")
		old := now.Add(-7 * time.Hour)
		series := ohlcvSeries{T: []int64{old.Unix()}, O: []float64{100}, H: []float64{101}, L: []float64{99}, C: []float64{100}, V: []float64{10}, AsOf: iso(old), UpdatedAt: iso(now), Source: "TradingView"}
		sharedDaily(t, s, root+":5m", series)
		code, value := request(t, mux, "/api/bars?symbol="+url.QueryEscape(symbol)+"&exchange="+exchange+"&interval=5m&nBars=1")
		if code != 200 || value["stale"] != true {
			t.Fatal("old Globex bar appeared fresh", root, code, value)
		}
	}
}

func TestOtherMarketObservationsDoNotUseUSEquitySession(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for _, symbol := range []string{"700.HK", "600000.SS", "000001.SZ", "HKEX:700"} {
		ticker := toYahoo(symbol)
		quote := M{"price": 10, "prevClose": 9, "asOf": iso(now.Add(-7 * time.Hour)), "fetchedAt": iso(now), "slot": publicSlot(now)}
		if err := s.store().SetShared(context.Background(), publicKey(kindQuote, ticker), quote, time.Hour); err != nil {
			t.Fatal(err)
		}
		_, value := request(t, mux, "/api/quotes?symbols="+url.QueryEscape(symbol))
		if got := obj(obj(value["quotes"])[symbol])["stale"]; got != false {
			t.Fatal("US session applied to other market", symbol, got)
		}
	}
}

func TestSparkUsesLastObservedCloseBeforeNullTail(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	series := M{"timestamp": []any{now.Add(-2 * time.Hour).Unix(), now.Unix()}, "close": []any{204, nil}}
	snapshot := M{"NVDA": series, "fetchedAt": iso(now), "slot": publicSlot(now, sparkCadence(now, "1d"))}
	if err := s.store().SetShared(context.Background(), publicKey(kindSpark, "NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, value := request(t, mux, "/api/spark?symbols=NVDA&range=1d")
	if obj(value["_snapshot"])["stale"] != false || obj(value["NVDA"])["stale"] != true {
		t.Fatal("null tail hid old observation", value)
	}
}

func TestOpeningGraceKeepsPreviousCloseCurrent(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 14, 31, 0, 0, time.UTC) // Monday 09:31 ET
	s.now = func() time.Time { return now }
	quote := M{"price": 204, "prevClose": 200, "asOf": iso(time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "NVDA"), quote, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, value := request(t, mux, "/api/quotes?symbols=NVDA")
	if got := obj(obj(value["quotes"])["NVDA"])["stale"]; got != false {
		t.Fatal("previous close stale before opening refresh window", got)
	}
	quote["asOf"] = iso(time.Date(2026, 10, 29, 20, 0, 0, 0, time.UTC))
	if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "NVDA"), quote, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, value = request(t, mux, "/api/quotes?symbols=NVDA")
	if got := obj(obj(value["quotes"])["NVDA"])["stale"]; got != true {
		t.Fatal("older session hidden by opening grace", got)
	}
}

func TestObservationAgeUsesSupportedBarPeriods(t *testing.T) {
	now := time.Date(2026, 11, 4, 17, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		interval string
		observed time.Time
		stale    bool
	}{
		{"1m", now.Add(-time.Hour), true},
		{"3m", now.Add(-time.Hour), true},
		{"5m", now.Add(-time.Hour), true},
		{"15m", now.Add(-time.Hour), true},
		{"30m", now.Add(-3 * time.Hour), true},
		{"45m", now.Add(-4 * time.Hour), true},
		{"1h", now.Add(-3 * time.Hour), true},
		{"2h", now.Add(-5 * time.Hour), true},
		{"3h", now.Add(-7 * time.Hour), true},
		{"4h", now.Add(-9 * time.Hour), true},
		{"1d", now.AddDate(0, 0, -3), true},
		{"1w", now.AddDate(0, 0, -15), true},
		{"1M", now.AddDate(0, -3, 0), true},
		{"1w", time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC), false},
		{"1M", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), false},
	} {
		t.Run(tc.interval+"/"+iso(tc.observed), func(t *testing.T) {
			if got := observationStale("NASDAQ:NVDA", tc.observed, now, tc.interval); got != tc.stale {
				t.Fatalf("interval=%s got stale=%v, want %v", tc.interval, got, tc.stale)
			}
		})
	}
}

func TestLongPeriodObservationKeepsItsPeriodAfterEquityClose(t *testing.T) {
	now := time.Date(2026, 11, 4, 23, 0, 0, 0, time.UTC)
	for _, interval := range []string{"1w", "1M"} {
		observed := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC)
		if observationStale("NASDAQ:NVDA", observed, now, interval) {
			t.Fatal("current long-period bar marked stale after equity close", interval)
		}
	}
}

func TestWatchlistFuturesSnapshotFitsTwelveHourCadence(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	old := now.Add(-7 * time.Hour)
	for _, root := range []string{"CME:ES1!", "CME_MINI:ES1!", "CBOT:ZB1!", "CBOT_MINI:YM1!", "COMEX:GC1!", "COMEX_MINI:MGC1!", "NYMEX:CL1!"} {
		t.Run(root, func(t *testing.T) {
			exchange, symbol, _ := strings.Cut(root, ":")
			series := ohlcvSeries{T: []int64{old.Unix()}, O: []float64{100}, H: []float64{101}, L: []float64{99}, C: []float64{100}, V: []float64{10}, AsOf: iso(old), UpdatedAt: iso(now), Source: "TradingView"}
			snapshot := series.bars(1)
			snapshot["fetchedAt"], snapshot["slot"] = iso(now), publicSlot(now)
			if err := s.store().SetShared(context.Background(), publicKey(kindBars, root+":5m"), snapshot, time.Hour); err != nil {
				t.Fatal(err)
			}
			code, value := request(t, mux, "/api/bars?symbol="+url.QueryEscape(symbol)+"&exchange="+exchange+"&interval=5m&nBars=1")
			if code != 200 || value["stale"] != false {
				t.Fatal("watchlist future exceeded its session window", code, value)
			}
		})
	}
}
