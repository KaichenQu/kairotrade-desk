package strategy

import (
	"reflect"
	"testing"
	"time"
)

func TestReconcileLifecycle(t *testing.T) {
	at := ny(t, "2026-11-11", "10:00")
	bars := []Bar{{Time: at.Add(-30 * time.Minute), Close: 99}, {Time: at, Close: 100}, {Time: at.Add(30 * time.Minute), Close: 101}}
	signal := Signal{ID: "row", StrategyID: "s", Symbol: "SPY", Direction: "long", SignalAt: at.Add(30 * time.Minute).UTC(), Status: "pending", ReferencePrice: 100, StopPrice: pointer(98), TargetPrice: pointer(104)}
	pending := Result{Stable: 1, State: State{Pending: &Pending{Action: "entry", Direction: "long", SignalTime: at, ReferencePrice: 100, Stop: pointer(98), Target: pointer(104)}}}
	rows, deletes := reconcile("s", "SPY", bars, pending, nil, at, false)
	if len(rows) != 1 || len(deletes) != 0 || rows[0].EntryAt != nil || rows[0].Status != "pending" || rows[0].ReferencePrice != 100 {
		t.Fatal(rows, deletes)
	}
	same, _ := reconcile("s", "SPY", bars, pending, []Signal{signal}, at, false)
	if len(same) != 1 || !reflect.DeepEqual(same[0], signal) {
		t.Fatal("idempotence", same)
	}
	trade := Trade{Direction: "long", SignalTime: at, FillTime: timePtr(at.Add(30 * time.Minute)), FillPrice: pointer(102), Stop: pointer(100), Target: pointer(106)}
	filled := Result{Stable: 1, Trades: []Trade{trade}}
	rows, _ = reconcile("s", "SPY", bars, filled, []Signal{signal}, at, false)
	if rows[0].Status != "open" || *rows[0].EntryPrice != 102 || *rows[0].StopPrice != 100 {
		t.Fatal(rows)
	}
	open := rows[0]
	filled.Trades[0].FillPrice = pointer(102.2)
	filled.Trades[0].FillTime = timePtr(at.Add(time.Hour))
	filled.Trades[0].Relocks = 1
	filled.Trades[0].Stop = pointer(97)
	filled.Trades[0].Target = pointer(112)
	rows, _ = reconcile("s", "SPY", bars, filled, []Signal{open}, at, false)
	if *rows[0].EntryPrice != 102 || !rows[0].EntryAt.Equal(*open.EntryAt) || *rows[0].StopPrice != 97 || *rows[0].TargetPrice != 112 {
		t.Fatal("relock/entry", rows)
	}
	for _, reason := range []string{"target", "stop", "rule", "reverse"} {
		filled.Trades[0].ExitReason = reason
		filled.Trades[0].ExitTime = timePtr(at.Add(time.Hour))
		filled.Trades[0].ExitPrice = pointer(111)
		rows, _ = reconcile("s", "SPY", bars, filled, []Signal{open}, at, false)
		want := reason
		if reason == "rule" || reason == "reverse" {
			want = "exit"
		}
		if rows[0].Status != want || *rows[0].ExitPrice != 111 {
			t.Fatal(rows)
		}
		final := rows[0]
		if out, del := reconcile("s", "SPY", bars, pending, []Signal{final}, at, false); len(out) != 0 || len(del) != 0 {
			t.Fatal("final changed", out, del)
		}
	}
	if out, _ := reconcile("s", "SPY", bars, pending, []Signal{open}, at, false); len(out) != 0 {
		t.Fatal("regressed open to pending", out)
	}
	rows, deletes = reconcile("s", "SPY", bars, Result{}, []Signal{signal}, at, false)
	if len(rows) != 0 || !reflect.DeepEqual(deletes, []string{"row"}) {
		t.Fatal("pending cancellation", rows, deletes)
	}
	rows, _ = reconcile("s", "SPY", bars, Result{}, []Signal{open}, at, false)
	if len(rows) != 1 || rows[0].Status != "unresolved" || rows[0].ExitPrice != nil {
		t.Fatal("open disappeared", rows)
	}
	signal.SignalAt = bars[0].Time.Add(-time.Hour)
	rows, deletes = reconcile("s", "SPY", bars, Result{}, []Signal{signal}, at, false)
	if len(rows) != 1 || rows[0].Status != "unresolved" || len(deletes) != 0 {
		t.Fatal("window expired", rows, deletes)
	}
	if out, _ := reconcile("s", "SPY", bars, pending, nil, at.Add(time.Hour), false); len(out) != 0 {
		t.Fatal("older than ten days inserted", out)
	}
	if out, _ := reconcile("s", "SPY", bars, pending, []Signal{open}, at.Add(time.Hour), false); len(out) != 0 {
		t.Fatal("regression", out)
	}
	pending.Stable = 2
	if out, _ := reconcile("s", "SPY", bars, pending, nil, at, false); len(out) != 0 {
		t.Fatal("warmup persisted", out)
	}
}

func TestReconcileStaleRetainsKnownExit(t *testing.T) {
	at := ny(t, "2026-11-02", "10:00")
	bars := []Bar{{Time: at, Close: 100}, {Time: at.Add(30 * time.Minute), Close: 101}}
	old := Signal{ID: "old", StrategyID: "s", Symbol: "SPY", Direction: "long", SignalAt: at.Add(30 * time.Minute).UTC(), Status: "open", ReferencePrice: 100, EntryAt: timePtr(at.Add(30 * time.Minute)), EntryPrice: pointer(102)}
	trade := Trade{Direction: "long", SignalTime: at, FillTime: old.EntryAt, FillPrice: old.EntryPrice, ExitTime: timePtr(at.Add(30 * time.Minute)), ExitPrice: pointer(104), ExitReason: "target", Stop: pointer(100), Target: pointer(104)}
	rows, _ := reconcile("s", "SPY", bars, Result{Trades: []Trade{trade}}, []Signal{old}, at.AddDate(0, 0, 2), true)
	if len(rows) != 1 || rows[0].Status != "target" || *rows[0].ExitPrice != 104 {
		t.Fatal("known exit lost", rows)
	}
	trade.ExitTime = nil
	trade.ExitPrice = nil
	trade.ExitReason = ""
	rows, _ = reconcile("s", "SPY", bars, Result{Trades: []Trade{trade}}, []Signal{old}, at.AddDate(0, 0, 2), true)
	if len(rows) != 1 || rows[0].Status != "unresolved" || rows[0].ExitPrice != nil {
		t.Fatal("stale open", rows)
	}
	old.Status = "pending"
	old.EntryAt = nil
	old.EntryPrice = nil
	rows, del := reconcile("s", "SPY", bars, Result{}, []Signal{old}, at, true)
	if len(rows) != 1 || rows[0].Status != "unresolved" || len(del) != 0 {
		t.Fatal("stale pending deleted", rows, del)
	}
}

func TestReconcileAdjustmentScale(t *testing.T) {
	at := ny(t, "2026-11-11", "10:00")
	bars := []Bar{{Time: at, Close: 100}, {Time: at.Add(30 * time.Minute), Close: 101}}
	for _, status := range []string{"open", "pending"} {
		t.Run(status, func(t *testing.T) {
			old := Signal{ID: "old", StrategyID: "s", Symbol: "SPY", Direction: "long", SignalAt: at.Add(30 * time.Minute).UTC(), Status: status, ReferencePrice: 398, StopPrice: pointer(380), TargetPrice: pointer(430)}
			result := Result{State: State{Pending: &Pending{Action: "entry", Direction: "long", SignalTime: at, Stop: pointer(95), Target: pointer(107.5)}}}
			if status == "open" {
				old.EntryAt = timePtr(at.Add(30 * time.Minute))
				old.EntryPrice = pointer(400)
				result = Result{Trades: []Trade{{Direction: "long", SignalTime: at, FillTime: old.EntryAt, FillPrice: pointer(100), Stop: pointer(95), Target: pointer(107.5), ExitTime: timePtr(at.Add(time.Hour)), ExitPrice: pointer(107.5), ExitReason: "target"}}}
			}
			rows, del := reconcile("s", "SPY", bars, result, []Signal{old}, at, false)
			want := old
			want.Status = "unresolved"
			if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) || len(del) != 0 {
				t.Fatal(rows, del)
			}
		})
	}
	// Reference unchanged but a materially different entry also invalidates the row.
	old := Signal{ID: "old", StrategyID: "s", Symbol: "SPY", Direction: "long", SignalAt: at.Add(30 * time.Minute).UTC(), Status: "open", ReferencePrice: 100, EntryAt: &at, EntryPrice: pointer(400), StopPrice: pointer(380), TargetPrice: pointer(430)}
	r := Result{Trades: []Trade{{Direction: "long", SignalTime: at, FillTime: &at, FillPrice: pointer(100), Stop: pointer(95), Target: pointer(108)}}}
	rows, _ := reconcile("s", "SPY", bars, r, []Signal{old}, at, false)
	if len(rows) != 1 || rows[0].Status != "unresolved" || *rows[0].StopPrice != 380 {
		t.Fatal(rows)
	}
	if priceChanged(100, 100.5) || !priceChanged(100, 100.501) {
		t.Fatal("0.5% tolerance")
	}
}
func TestReconcileExistingBeforeStableAndStaleInsert(t *testing.T) {
	at := ny(t, "2026-11-11", "10:00")
	bars := []Bar{{Time: at, Close: 100}, {Time: at.Add(30 * time.Minute), Close: 101}}
	old := Signal{ID: "old", StrategyID: "s", Symbol: "SPY", Direction: "long", SignalAt: at.Add(30 * time.Minute).UTC(), Status: "open", ReferencePrice: 100, EntryAt: &at, EntryPrice: pointer(100)}
	result := Result{Stable: 216, Trades: []Trade{{Direction: "long", SignalTime: at, FillTime: &at, FillPrice: pointer(100), Stop: pointer(98), Target: pointer(104)}}}
	rows, _ := reconcile("s", "SPY", bars, result, []Signal{old}, at.AddDate(0, 0, 20), false)
	if len(rows) != 1 || rows[0].Status != "open" || *rows[0].StopPrice != 98 {
		t.Fatal(rows)
	}
	result.Stable = 0
	for _, final := range []bool{false, true} {
		if final {
			result.Trades[0].ExitTime = &at
			result.Trades[0].ExitPrice = pointer(104)
			result.Trades[0].ExitReason = "target"
		}
		if rows, _ := reconcile("s", "SPY", bars, result, nil, at, true); len(rows) != 0 {
			t.Fatal("stale insertion", rows)
		}
	}
}
