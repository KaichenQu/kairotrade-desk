package strategy

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestInjectedWarmupCalendarErrorUnresolvesOnlyOldRow(t *testing.T) {
	s, store, _, _ := auditLifecycleFixture(t, 45)
	calls := 0
	s.historyStart = func(time.Time, int) (time.Time, error) { calls++; return time.Time{}, ErrUnavailable }
	_, err := s.execute(context.Background())
	if err != nil || calls != 1 || store.saves != 1 || store.signals[0].Status != "unresolved" {
		t.Fatal(err, calls, store.saves, store.signals[0])
	}
	if store.rows[0].LastRunAt == nil {
		t.Fatal("healthy symbols did not complete")
	}
}
func TestGraceEmptyBarsCompleteSlotFirstAttempt(t *testing.T) {
	s, store, source, _ := auditLifecycleFixture(t, 2)
	source.batch.Bars["QQQ"] = nil
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	due, _ := DueSlot(s.now())
	s.refresh(context.Background(), false)
	if needsRun(store.rows, due) || store.signals[0].Status != "open" {
		t.Fatal(store.rows, store.signals[0])
	}
	s.refresh(context.Background(), false)
	if source.calls != 1 || strings.Contains(logs.String(), "strategy_run_incomplete") {
		t.Fatal(source.calls, logs.String())
	}
}

func TestClippedATRReplayKeepsStoredRiskLevels(t *testing.T) {
	s, store, _, bars := auditLifecycleFixture(t, 120)
	store.rows[0].Definition.Series[0].Expr = expr("atr", float64(14))
	bars = append([]Bar(nil), bars...)
	bars[len(bars)-1].Low = 97
	s.source = windowBars{bars}
	_, err := s.execute(context.Background())
	row := store.signals[0]
	if err != nil || row.Status != "unresolved" || row.StopPrice == nil || *row.StopPrice != 98 || row.TargetPrice == nil || *row.TargetPrice != 104 {
		t.Fatal(err, row)
	}
}
