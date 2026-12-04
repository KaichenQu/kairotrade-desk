package strategy

import (
	"context"
	"testing"

	"kairotrade/internal/core"
)

func TestCacheLossPreservesAllOpenRelockingSignals(t *testing.T) {
	s, store, _, _ := auditLifecycleFixture(t, 2)
	store.rows[0].Definition.Risk.RelockOnSignal = true
	store.signals = nil
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := append([]Signal(nil), store.signals...)
	if len(before) < 2 {
		t.Fatal("fixture needs multiple open signals", before)
	}
	s.app.Cache = core.NewCache("")
	if _, err := s.execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, old := range before {
		found := false
		for _, got := range store.signals {
			if signalKey(old) == signalKey(got) {
				found = true
				if got.Status != "open" || *got.StopPrice != *old.StopPrice || *got.TargetPrice != *old.TargetPrice || got.replayThrough == nil || old.replayThrough == nil || !got.replayThrough.Equal(*old.replayThrough) {
					t.Fatalf("cache loss changed durable signal: old=%+v new=%+v", old, got)
				}
			}
		}
		if !found {
			t.Fatal("open signal lost", old)
		}
	}
}

func TestPreReleaseRowsHaveOneTimeBoundaryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		relocking    bool
	}{
		{"open_relocking", "open", true},
		{"pending_relocking", "pending", true},
		{"open_fixed", "open", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, _, _ := auditLifecycleFixture(t, 2)
			store.rows[0].Definition.Risk.RelockOnSignal = tc.relocking
			store.signals[0].Status = tc.status
			if tc.status == "pending" {
				store.signals[0].EntryAt = nil
				store.signals[0].EntryPrice = nil
			}
			if _, err := s.execute(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := store.signals[0]
			want := "open"
			if tc.relocking {
				want = "unresolved"
			}
			if got.Status != want || *got.StopPrice != 98 || *got.TargetPrice != 104 || got.ExitAt != nil || got.ExitPrice != nil {
				t.Fatal(got)
			}
			if _, err := s.execute(context.Background()); err != nil {
				t.Fatal(err)
			}
			if tc.relocking {
				for _, update := range store.updates {
					for _, signal := range update.Signals {
						if signal.ID == "held" {
							t.Fatal("legacy transition repeated", signal)
						}
					}
				}
			}
		})
	}
}
