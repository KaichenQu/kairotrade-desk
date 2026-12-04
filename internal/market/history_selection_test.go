package market

import (
	"context"
	"testing"
	"time"
)

func TestRepairedDailyStoreBeatsOlderExchangeSnapshot(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC) // Sunday after Friday's close
	s.now = func() time.Time { return now }
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	thursday := friday.AddDate(0, 0, -1)
	store := ohlcvSeries{T: []int64{friday.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(friday), UpdatedAt: iso(now), Source: "Yahoo Finance"}
	sharedDaily(t, s, "US:NVDA:1d", store)
	snapshot := M{"bars": []any{M{"time": iso(thursday), "open": 210, "high": 215, "low": 208, "close": 213, "volume": 100}}, "source": "TradingView", "asOf": iso(thursday), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=1")
	bar := obj(arr(value["bars"])[0])
	if code != 200 || bar["time"] != iso(friday) || bar["open"] != float64(200) || bar["high"] != float64(205) || bar["low"] != float64(198) || bar["close"] != float64(204) || value["stale"] != false {
		t.Fatal("newer daily store did not win with real OHLC", code, value)
	}
}

func TestRepairedDailyStoreKeepsOlderSnapshotHistory(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	series := ohlcvSeries{T: []int64{friday.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(friday), UpdatedAt: iso(now), Source: "Yahoo Finance"}
	sharedDaily(t, s, "US:NVDA:1d", series)
	old := []any{}
	for day := 3; day > 0; day-- {
		old = append(old, seriesBar(friday.AddDate(0, 0, -day), 100+float64(day)))
	}
	saved := M{"bars": old, "source": "TradingView", "asOf": iso(friday.AddDate(0, 0, -1)), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), saved, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=3")
	bars := arr(value["bars"])
	if code != 200 || len(bars) != 3 || value["partial"] != false || value["asOf"] != iso(friday) || value["source"] != "Yahoo Finance" {
		t.Fatal("new daily tail discarded available history or metadata", code, value)
	}
	if obj(bars[0])["time"] != iso(friday.AddDate(0, 0, -2)) || obj(bars[2])["close"] != float64(204) {
		t.Fatal("wrong merged history", value)
	}
}

func TestSameDateExchangeSnapshotKeepsBarsAndSource(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	storeAt := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	snapshotAt := time.Date(2026, 10, 30, 13, 30, 0, 0, time.UTC)
	sharedDaily(t, s, "US:NVDA:1d", ohlcvSeries{T: []int64{storeAt.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(storeAt), UpdatedAt: iso(now), Source: "Yahoo Finance"})
	snapshot := M{"bars": []any{M{"time": iso(snapshotAt), "open": 300, "high": 305, "low": 298, "close": 304, "volume": 100}}, "source": "TradingView", "asOf": iso(snapshotAt), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=1")
	bars := arr(value["bars"])
	if code != 200 || len(bars) != 1 || obj(bars[0])["close"] != float64(304) || value["source"] != "TradingView" || value["asOf"] != iso(snapshotAt) {
		t.Fatal("same-date snapshot was relabelled or replaced", code, value)
	}
}

func TestDailySelectionUsesUTCRowDate(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	storeAt := time.Date(2026, 10, 30, 0, 30, 0, 0, time.UTC)
	snapshotAt := time.Date(2026, 10, 29, 22, 0, 0, 0, time.UTC)
	sharedDaily(t, s, "US:NVDA:1d", ohlcvSeries{T: []int64{storeAt.Unix()}, O: []float64{200}, H: []float64{205}, L: []float64{198}, C: []float64{204}, V: []float64{100}, AsOf: iso(storeAt), UpdatedAt: iso(now), Source: "Yahoo Finance"})
	snapshot := M{"bars": []any{M{"time": iso(snapshotAt), "open": 300, "high": 305, "low": 298, "close": 304, "volume": 100}}, "source": "TradingView", "asOf": iso(snapshotAt), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=2")
	bars := arr(value["bars"])
	if code != 200 || len(bars) != 2 || obj(bars[0])["time"] != iso(snapshotAt) || obj(bars[1])["time"] != iso(storeAt) || value["source"] != "Yahoo Finance" {
		t.Fatal("UTC date selection lost older history or source", code, value)
	}
}

func TestRepairedDailyStoreOverridesOlderSnapshotOverlaps(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 1, 21, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	store := ohlcvSeries{UpdatedAt: iso(now), AsOf: iso(friday), Source: "Yahoo Finance"}
	for days := 2; days >= 0; days-- {
		store.T = append(store.T, friday.AddDate(0, 0, -days).Unix())
		store.O = append(store.O, 100)
		store.H = append(store.H, 101)
		store.L = append(store.L, 99)
		store.C = append(store.C, 100)
		store.V = append(store.V, 10)
	}
	sharedDaily(t, s, "US:NVDA:1d", store)
	snapshot := M{"bars": []any{
		M{"time": iso(friday.AddDate(0, 0, -2)), "open": 200, "high": 205, "low": 198, "close": 204, "volume": 200},
		M{"time": iso(friday.AddDate(0, 0, -1)), "open": 200, "high": 205, "low": 198, "close": 204, "volume": 200},
	}, "source": "TradingView", "asOf": iso(friday.AddDate(0, 0, -1)), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=3")
	bars := arr(value["bars"])
	if code != 200 || len(bars) != 3 || value["source"] != "Yahoo Finance" {
		t.Fatal("selected store history missing", code, value)
	}
	for _, raw := range bars {
		if bar := obj(raw); bar["open"] != float64(100) || bar["high"] != float64(101) || bar["low"] != float64(99) || bar["close"] != float64(100) {
			t.Fatal("older snapshot replaced a repaired store row", value)
		}
	}
}

func TestRepairedDailyStoreDropsInvalidOlderSnapshotRows(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := parseISO("2026-11-01T21:00:00Z")
	s.now = func() time.Time { return now }
	friday := parseISO("2026-10-30T20:00:00Z")
	sharedDaily(t, s, "US:NVDA:1d", ohlcvSeries{T: []int64{friday.Unix()}, O: []float64{100}, H: []float64{101}, L: []float64{99}, C: []float64{100}, V: []float64{10}, AsOf: iso(friday), UpdatedAt: iso(now), Source: "Yahoo Finance"})
	snapshot := M{"bars": []any{
		seriesBar(friday.AddDate(0, 0, -3), 100),
		M{"time": iso(friday.AddDate(0, 0, -2)), "open": nil, "high": nil, "low": nil, "close": 3, "volume": 10},
		M{"time": iso(friday.AddDate(0, 0, -1)), "open": 100, "high": 90, "low": 110, "close": 100, "volume": 10},
	}, "source": "TradingView", "asOf": iso(friday.AddDate(0, 0, -1)), "fetchedAt": iso(now), "slot": publicSlot(now)}
	if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:NVDA:1d"), snapshot, time.Hour); err != nil {
		t.Fatal(err)
	}
	code, value := request(t, mux, "/api/bars?symbol=NVDA&exchange=NASDAQ&interval=1d&nBars=4")
	bars := arr(value["bars"])
	if code != 200 || len(bars) != 2 || value["partial"] != true || value["source"] != "Yahoo Finance" {
		t.Fatal("invalid snapshot rows survived the repaired-store merge", code, value)
	}
	if obj(bars[0])["time"] != iso(friday.AddDate(0, 0, -3)) || obj(bars[1])["time"] != iso(friday) {
		t.Fatal("valid older history or selected store tail was lost", value)
	}
}
