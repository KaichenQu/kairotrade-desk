package strategy

import (
	"context"
	"testing"
	"time"
)

func TestRelockingRecoveryKeepsItsOwnBoundary(t *testing.T) {
	for _, missing := range []bool{false, true} {
		s, store, source, bars := auditLifecycleFixture(t, 2)
		store.rows[0].Definition.Risk.RelockOnSignal = true
		through := bars[len(bars)-1].Time
		store.signals[0].replayThrough = timePtr(through)
		if missing {
			source.batch.Bars["QQQ"] = nil
		} else {
			source.batch.Errors["QQQ"] = context.DeadlineExceeded
		}
		if _, err := s.execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		if store.signals[0].Status != "open" || store.rows[0].LastBarAt == nil || !store.rows[0].LastBarAt.After(through) {
			t.Fatal(store.signals, store.rows)
		}
		restored := append([]Bar(nil), bars...)
		restored[len(restored)-1].Low = 97
		source.batch.Bars["QQQ"] = restored
		delete(source.batch.Errors, "QQQ")
		if _, err := s.execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		if store.signals[0].Status != "stop" || *store.signals[0].ExitPrice != 98 {
			t.Fatal("recovered stop skipped", store.signals[0])
		}
	}
}

func TestBoundaryCloseRetainsNextOpenAction(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		d, bars := relockPublicationFixture()
		bars[2].Volume = 1000
		d.Long.Exit = expr("==", "volume", float64(1000))
		bars[1].Volume = 1100
		bars[3].Low = 99
		if reverse {
			d.Long.Exit = false
			d.Short = &Side{Entry: expr("==", "volume", float64(1000)), Exit: false}
		}
		before, err := Evaluate(d, bars[:3])
		if err != nil || before.State.Open == nil || before.State.Pending == nil {
			t.Fatal(before, err)
		}
		trade := before.State.Open
		stored := Signal{Status: "open", Symbol: "SPY", Direction: trade.Direction, SignalAt: trade.SignalTime.Add(30 * time.Minute).UTC(), ReferencePrice: bars[0].Close, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target, replayThrough: timePtr(bars[2].Time.Add(30 * time.Minute))}
		result, err := evaluateStored(d, bars, []Signal{stored})
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := reconcile("strategy", "SPY", bars, result, []Signal{stored}, bars[0].Time, false)
		if len(rows) < 1 || rows[0].Status != "exit" || rows[0].ExitAt == nil || !rows[0].ExitAt.Equal(bars[3].Time) {
			t.Fatal(rows, result)
		}
	}
}

func TestReplayBoundaryDoesNotRegressWithOlderSourceBars(t *testing.T) {
	s, store, source, bars := auditLifecycleFixture(t, 2)
	store.rows[0].Definition.Risk.RelockOnSignal = true
	through := bars[len(bars)-1].Time.Add(30 * time.Minute)
	store.signals[0].replayThrough = timePtr(through)
	for _, symbol := range []string{"QQQ", "SPY"} {
		source.batch.Bars[symbol] = bars[:len(bars)-1]
	}
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := store.signals[0].replayThrough
	if got == nil || !got.Equal(through) {
		t.Fatal(got)
	}
}

func TestStoredReplayBoundaryRejectsInvalidTimesWithoutTerminalizing(t *testing.T) {
	for _, value := range []string{"zero", "future", "before_entry"} {
		s, store, _, _ := auditLifecycleFixture(t, 2)
		store.rows[0].Definition.Risk.RelockOnSignal = true
		through := time.Time{}
		if value == "future" {
			through = s.now().Add(time.Hour)
		}
		if value == "before_entry" {
			through = store.signals[0].EntryAt.Add(-time.Minute)
		}
		store.signals[0].replayThrough = &through
		if _, err := s.execute(context.Background()); err == nil || store.saves != 0 || store.signals[0].Status != "open" || *store.signals[0].StopPrice != 98 || *store.signals[0].TargetPrice != 104 {
			t.Fatal(value, err, store.signals)
		}
	}
}
