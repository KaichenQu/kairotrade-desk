package strategy

import (
	"context"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

func auditLifecycleFixture(t *testing.T, age int) (*Service, *memoryStore, *fixtureBars, []Bar) {
	t.Helper()
	s, store, source := serviceFixture(t)
	d := simple()
	d.Long.Entry = expr(">", "volume", float64(1500))
	d.Long.Exit = false
	testRisk(&d)
	store.rows[0].Definition = d
	start, err := tradingStart(s.now(), age+5)
	if err != nil {
		t.Fatal(err)
	}
	bars := []Bar{}
	for day := start; !day.After(s.now()); day = day.AddDate(0, 0, 1) {
		close, ok := market.EquityClose(day)
		if !ok {
			continue
		}
		open := time.Date(close.Year(), close.Month(), close.Day(), 9, 30, 0, 0, close.Location())
		for at := open; at.Before(close); at = at.Add(30 * time.Minute) {
			bars = append(bars, Bar{Time: at, Open: 100, High: 101, Low: 99, Close: 100, Volume: 1000})
		}
	}
	signalDay, err := tradingStart(s.now(), age)
	if err != nil {
		t.Fatal(err)
	}
	index := -1
	for i := range bars {
		if bars[i].Time.Format("2006-01-02") == signalDay.Format("2006-01-02") {
			index = i
			break
		}
	}
	if index < 13 {
		t.Fatal("not enough warmup")
	}
	bars[index].Volume = 2000
	at := bars[index].Time.Add(30 * time.Minute).UTC()
	entry := bars[index+1].Time
	store.signals = []Signal{{ID: "held", StrategyID: "builtin", Symbol: "QQQ", Direction: "long", SignalAt: at, Status: "open", ReferencePrice: 100, EntryAt: &entry, EntryPrice: pointer(100), StopPrice: pointer(98), TargetPrice: pointer(104)}}
	source.batch.Bars["SPY"] = bars
	source.batch.Bars["QQQ"] = bars
	return s, store, source, bars
}

func TestEmptySymbolKeepsRecentSignalThenRecovers(t *testing.T) {
	for _, status := range []string{"pending", "open"} {
		t.Run(status, func(t *testing.T) {
			s, store, source, bars := auditLifecycleFixture(t, 2)
			store.signals[0].Status = status
			if status == "pending" {
				store.signals[0].EntryAt = nil
				store.signals[0].EntryPrice = nil
			}
			source.batch.Bars["QQQ"] = nil
			if _, err := s.execute(context.Background()); err != nil {
				t.Fatal(err)
			}
			if store.signals[0].Status != status {
				t.Fatal("empty response terminalized recent signal", store.signals[0])
			}
			if needsRun(store.rows, s.now()) {
				t.Fatal("grace-period empty response retried the slot")
			}
			restored := append([]Bar(nil), bars...)
			restored[len(restored)-1].Low = 97
			source.batch.Bars["QQQ"] = restored
			if _, err := s.execute(context.Background()); err != nil {
				t.Fatal(err)
			}
			if store.signals[0].Status != "stop" {
				t.Fatal("recovered bars did not resolve signal", store.signals[0])
			}
		})
	}
}

func TestPartialEvaluationKeepsSlotDueAndGoodSignals(t *testing.T) {
	s, store, source, bars := auditLifecycleFixture(t, 2)
	before := s.now().Add(-time.Hour)
	store.rows[0].LastRunAt = &before
	source.batch.Bars["QQQ"] = append(append([]Bar(nil), bars...), bars[len(bars)-1])
	stats, err := s.execute(context.Background())
	if err != nil || stats.Errors != 1 {
		t.Fatal(stats, err)
	}
	if !needsRun(store.rows, s.now()) {
		t.Fatal("partial evaluation advanced the completed slot")
	}
	found := false
	for _, r := range store.signals {
		if r.Symbol == "SPY" {
			found = true
		}
	}
	if !found {
		t.Fatal("healthy symbol was not saved")
	}
}

type windowBars struct{ bars []Bar }

func (w windowBars) Fetch(_ context.Context, symbols []string, start, end time.Time) (BarBatch, error) {
	out := BarBatch{Bars: map[string][]Bar{}, Errors: map[string]error{}}
	for _, symbol := range symbols {
		for _, bar := range w.bars {
			if !bar.Time.Before(start) && !bar.Time.After(end) {
				out.Bars[symbol] = append(out.Bars[symbol], bar)
			}
		}
	}
	return out, nil
}
func TestOpenSignalBeyondWindowStillExits(t *testing.T) {
	s, store, _, bars := auditLifecycleFixture(t, 45)
	bars = append([]Bar(nil), bars...)
	bars[len(bars)-1].Low = 97
	s.source = windowBars{bars}
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.signals[0].Status != "stop" || store.signals[0].ExitPrice == nil || *store.signals[0].ExitPrice != 98 {
		t.Fatal("old open signal lost its exit", store.signals[0])
	}
}

func TestStoredStrategiesWithoutCollectorKeys(t *testing.T) {
	s, _, _ := serviceFixture(t)
	for _, key := range []string{"APCA_API_KEY_ID", "APCA_API_SECRET_KEY", "FINNHUB_API_KEY", "ANTHROPIC_API_KEY"} {
		delete(s.app.Env, key)
	}
	for _, path := range []string{"/api/strategies", "/api/strategies/c41-core-v2"} {
		if code, out := callAPI(t, s, "GET", path, "", core.User{ID: "reader"}); code != 200 {
			t.Fatal(path, code, out)
		}
		if code, _ := callAPI(t, s, "GET", path, "", core.User{}); code != 401 {
			t.Fatal(path, code)
		}
	}
}

func TestEmptySymbolRequiresFiveTradingDates(t *testing.T) {
	s, store, source, _ := auditLifecycleFixture(t, 2)
	source.batch.Bars["QQQ"] = nil
	for i, date := range []string{"2026-11-11", "2026-11-12", "2026-11-13", "2026-11-16", "2026-11-17"} {
		now := ny(t, date, "16:17")
		s.now = func() time.Time { return now }
		if _, err := s.execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		want := "open"
		if i == 4 {
			want = "unresolved"
		}
		if store.signals[0].Status != want {
			t.Fatal(date, store.signals[0])
		}
	}
}

func TestExtendedWindowDoesNotChangeAnotherStrategy(t *testing.T) {
	s, store, _, bars := auditLifecycleFixture(t, 45)
	old := store.signals[0]
	old.StrategyID = "older"
	old.ID = "older-position"
	recent := old
	recent.StrategyID = "builtin"
	recent.ID = "recent-position"
	recentDay, _ := tradingStart(s.now(), 2)
	bars = append([]Bar(nil), bars...)
	for i := range bars {
		if bars[i].Time.Format("2006-01-02") == recentDay.Format("2006-01-02") {
			bars[i].Volume = 2000
			recent.SignalAt = bars[i].Time.Add(30 * time.Minute).UTC()
			recent.EntryAt = timePtr(bars[i+1].Time)
			break
		}
	}
	older := store.rows[0]
	older.ID = "older"
	older.Slug = "older"
	store.rows = append(store.rows, older)
	store.signals = []Signal{recent, old}
	s.source = windowBars{bars}
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, row := range store.signals {
		if row.ID == recent.ID && row.Status != "open" {
			t.Fatal("another strategy changed the evaluation window", row)
		}
	}
}
