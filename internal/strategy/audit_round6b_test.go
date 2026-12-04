package strategy

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestClippedATRUsesImmutableStoredBracket(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, tc := range []struct {
			name      string
			low, high float64
			status    string
		}{
			{"recomputed_stop_only", 97.8, 101, "open"},
			{"recomputed_target_only", 99, 104.5, "open"},
			{"stored_stop", 97.5, 101, "stop"},
			{"stored_target", 99, 105, "target"},
		} {
			name := tc.name
			if enabled {
				name += "/relocking_enabled"
			}
			t.Run(name, func(t *testing.T) {
				s, store, _, bars := auditLifecycleFixture(t, 120)
				d := store.rows[0].Definition
				d.Series[0].Expr = expr("atr", float64(14))
				d.Risk.RelockOnSignal = enabled
				store.rows[0].Definition = d
				bars = append([]Bar(nil), bars...)
				capStart, _ := tradingStart(s.now(), 120)
				index := 0
				for i := range bars {
					bars[i].Volume = 1000
					if bars[i].Time.Before(capStart) {
						bars[i].High = 102
						bars[i].Low = 98
					} else if index == 0 {
						index = i
					}
				}
				bars[index+20].Volume = 2000
				full, err := Evaluate(d, bars)
				if err != nil || len(full.Trades) != 1 {
					t.Fatal(err, full)
				}
				original := full.Trades[0]
				if original.ExitTime != nil || math.Abs(*original.Stop-97.57815622489827) > 1e-9 || math.Abs(*original.Target-104.84368755020347) > 1e-9 {
					t.Fatal("fixture bracket", original)
				}
				sig := store.signals[0]
				sig.SignalAt = original.SignalTime.Add(30 * time.Minute).UTC()
				sig.EntryAt, sig.EntryPrice = original.FillTime, original.FillPrice
				sig.StopPrice, sig.TargetPrice = original.Stop, original.Target
				store.signals[0] = sig
				bars[len(bars)-1].Low, bars[len(bars)-1].High = tc.low, tc.high
				clipped := bars[index:]
				replay, err := Evaluate(d, clipped)
				if err != nil || len(replay.Trades) != 1 || math.Abs(*replay.Trades[0].Stop-98) > 1e-9 || math.Abs(*replay.Trades[0].Target-104) > 1e-9 {
					t.Fatal("fixture replay", replay, err)
				}
				store.rows[0].LastBarAt = timePtr(bars[len(bars)-1].Time)
				store.signals[0].replayThrough = timePtr(bars[len(bars)-1].Time)
				s.source = windowBars{bars}
				if _, err := s.execute(context.Background()); err != nil {
					t.Fatal(err)
				}
				got := store.signals[0]
				if got.Status != tc.status || *got.StopPrice != *sig.StopPrice || *got.TargetPrice != *sig.TargetPrice {
					t.Fatalf("stored bracket changed: before=%+v after=%+v", sig, got)
				}
				if tc.status == "open" {
					if got.ExitAt != nil || got.ExitPrice != nil {
						t.Fatal(got)
					}
				} else {
					want := sig.StopPrice
					if tc.status == "target" {
						want = sig.TargetPrice
					}
					if got.ExitPrice == nil || *got.ExitPrice != *want {
						t.Fatal("exit must use stored level", got)
					}
				}
			})
		}
	}

}

func TestStoredRelockUsesPublicationBoundary(t *testing.T) {
	d, bars := relockPublicationFixture()
	bars[2].Open, bars[2].Close, bars[2].Low, bars[2].High = 99, 99, 98.5, 99.5
	bars[3].Low = 99.5
	original, err := Evaluate(d, bars[:3])
	if err != nil || original.State.Open == nil {
		t.Fatal(original, err)
	}
	trade := original.State.Open
	if *trade.Stop != 99 || *trade.Target != 102 {
		t.Fatal(trade)
	}
	stored := Signal{ID: "held", Status: "open", Symbol: "SPY", Direction: trade.Direction, SignalAt: trade.SignalTime.Add(30 * time.Minute).UTC(), ReferencePrice: bars[0].Close, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target}
	stored.replayThrough = timePtr(bars[2].Time.Add(30 * time.Minute))
	replay, err := evaluateStored(d, bars, []Signal{stored})
	if err != nil {
		t.Fatal(err)
	}
	rows, deletes := reconcile("strategy", "SPY", bars, replay, []Signal{stored}, bars[0].Time, false)
	if len(rows) != 1 || len(deletes) != 0 || rows[0].Status != "open" || rows[0].ExitAt != nil || rows[0].ExitPrice != nil || *rows[0].StopPrice != 99 || *rows[0].TargetPrice != 102 {
		t.Fatal(rows, deletes)
	}
}

func TestStoredBracketAllowsNewRelock(t *testing.T) {
	d, bars := relockPublicationFixture()
	before, err := Evaluate(d, bars[:2])
	if err != nil || before.State.Open == nil {
		t.Fatal(before, err)
	}
	trade := before.State.Open
	stored := Signal{Status: "open", Symbol: "SPY", Direction: trade.Direction, SignalAt: trade.SignalTime.Add(30 * time.Minute).UTC(), ReferencePrice: bars[0].Close, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target}
	stored.replayThrough = timePtr(bars[1].Time.Add(30 * time.Minute))
	result, err := evaluateStored(d, bars, []Signal{stored})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := reconcile("strategy", "SPY", bars, result, []Signal{stored}, bars[0].Time, false)
	if len(rows) != 1 || rows[0].Status != "open" || *rows[0].StopPrice != 96.5 || *rows[0].TargetPrice != 107 || result.Trades[0].Relocks != 1 {
		t.Fatal(rows, result)
	}
}

func TestStoredRelockNeedsProcessedBoundary(t *testing.T) {
	d, bars := relockPublicationFixture()
	before, err := Evaluate(d, bars[:2])
	if err != nil {
		t.Fatal(err)
	}
	trade := before.State.Open
	stored := Signal{Status: "open", Symbol: "SPY", Direction: trade.Direction, SignalAt: trade.SignalTime.Add(30 * time.Minute).UTC(), ReferencePrice: bars[0].Close, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target}
	result, err := evaluateStored(d, bars, []Signal{stored})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := reconcile("strategy", "SPY", bars, result, []Signal{stored}, bars[0].Time, false)
	if len(rows) != 1 || rows[0].Status != "unresolved" || rows[0].ExitAt != nil || *rows[0].StopPrice != *stored.StopPrice || *rows[0].TargetPrice != *stored.TargetPrice {
		t.Fatal(rows)
	}
}

func TestFinalRetryKeepsNewerCompletionAndHealthyUpdates(t *testing.T) {
	s, store, source, _ := auditLifecycleFixture(t, 2)
	due, _ := DueSlot(s.now())
	previous := due.Add(time.Second)
	store.rows[0].LastRunAt = &previous
	other := store.rows[0]
	other.ID, other.Slug, other.LastRunAt = "other", "other", nil
	store.rows = append(store.rows, other)
	now := due.Add(10 * time.Minute)
	s.now = func() time.Time { return now }
	source.batch.Errors["QQQ"] = context.DeadlineExceeded
	ctx := context.WithValue(context.Background(), strategyAttemptKey{}, strategyAttempt{Slot: due, Name: "final", Final: true})
	if _, err := s.execute(ctx); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, update := range store.updates {
		if update.StrategyID == "builtin" {
			found = true
			if len(update.Signals) == 0 || update.LastRunAt == nil || !update.LastRunAt.Equal(previous) {
				t.Fatal(update)
			}
		}
	}
	if !found {
		t.Fatal("missing strategy update")
	}
}
