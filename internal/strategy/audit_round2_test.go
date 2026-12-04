package strategy

import (
	"bytes"
	"context"
	"encoding/json"
	"kairotrade/internal/scan"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIncompleteFirstRunKeepsNullLastRunAt(t *testing.T) {
	s, store, source, bars := auditLifecycleFixture(t, 2)
	source.batch.Bars["QQQ"] = append(append([]Bar(nil), bars...), bars[len(bars)-1])
	_, err := s.execute(context.Background())
	raw, _ := json.Marshal(store.updates)
	if err != nil || !strings.Contains(string(raw), `"last_run_at":null`) || strings.Contains(string(raw), "0001-01-01") {
		t.Fatal(err, string(raw))
	}
}
func TestLastAttemptCompletesIncompleteStrategySlot(t *testing.T) {
	s, store, source, bars := auditLifecycleFixture(t, 2)
	source.batch.Bars["QQQ"] = append(append([]Bar(nil), bars...), bars[len(bars)-1])
	now := s.now()
	due, _ := DueSlot(now)
	s.now = func() time.Time { return now }
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	for attempt := 1; attempt <= scan.ScanMaxAttempts; attempt++ {
		s.refresh(context.Background(), false)
		if needsRun(store.rows, due) != (attempt < scan.ScanMaxAttempts) {
			t.Fatal(attempt, store.rows)
		}
		now = now.Add(scan.ScanRetryDelay)
	}
	if !needsRun(store.rows, due.Add(30*time.Minute)) || strings.Count(logs.String(), "strategy_run_incomplete") != 1 || !strings.Contains(logs.String(), "symbols_failed=1") {
		t.Fatal(store.rows, logs.String())
	}
}
func TestOpenHistoryStopsAtTradingDayCap(t *testing.T) {
	for _, age := range []int{45, 120, 190} {
		t.Run(strconv.Itoa(age), func(t *testing.T) {
			s, store, source, _ := auditLifecycleFixture(t, age)
			fresh := store.rows[0]
			fresh.ID = "fresh"
			fresh.Slug = "fresh"
			store.rows = append(store.rows, fresh)
			recorder := &round2Windows{source: source}
			s.source = recorder
			_, err := s.execute(context.Background())
			if store.rows[1].LastRunAt == nil || store.rows[1].LastRunAt.Before(s.now()) {
				t.Fatal("other strategy did not complete", store.rows)
			}
			oldest, _ := tradingStart(s.now(), 120)
			if err != nil || recorder.start.Before(oldest) {
				t.Fatal(age, err, recorder.start, oldest)
			}
			if age > 120 && store.signals[0].Status != "unresolved" {
				t.Fatal(age, store.signals[0])
			}
			if age <= 120 && store.signals[0].Status != "open" {
				t.Fatal(age, store.signals[0])
			}
		})
	}
}
func TestPositionBeforeHistoryCapUnresolvesOnlyOldRow(t *testing.T) {
	s, store, source := serviceFixture(t)
	source.batch.Bars = loadServiceBars(t)
	entry := ny(t, "2026-02-02", "10:00")
	store.signals = []Signal{{ID: "old", StrategyID: "builtin", Symbol: "QQQ", Direction: "long", SignalAt: entry, Status: "open", EntryAt: &entry, EntryPrice: pointer(100)}}
	_, err := s.execute(context.Background())
	if err != nil || store.saves != 1 || store.signals[0].Status != "unresolved" {
		t.Fatal(err, store.saves, store.signals)
	}
	found := false
	for _, sig := range store.signals {
		found = found || sig.Symbol == "SPY"
	}
	if !found {
		t.Fatal("healthy symbol lost")
	}
}

type round2Windows struct {
	source BarSource
	start  time.Time
}

func (r *round2Windows) Fetch(ctx context.Context, symbols []string, start, end time.Time) (BarBatch, error) {
	if r.start.IsZero() || start.Before(r.start) {
		r.start = start
	}
	return r.source.Fetch(ctx, symbols, start, end)
}

func TestExpiredPositionDoesNotFetchFormerFollowedSymbol(t *testing.T) {
	s, store, source, _ := auditLifecycleFixture(t, 190)
	store.signals[0].Symbol = "OLD"
	source.batch.Errors["OLD"] = ErrUnavailable
	_, err := s.execute(context.Background())
	if err != nil || store.saves != 1 || store.signals[0].Status != "unresolved" {
		t.Fatal(err, store.saves, store.signals)
	}
	for _, symbol := range source.requested {
		if symbol == "OLD" {
			t.Fatal("expired symbol still fetched")
		}
	}
}
