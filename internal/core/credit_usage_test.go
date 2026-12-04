package core

import (
	"context"
	"errors"
	"testing"
)

func TestUsageLeaseFailsClosedWithoutReservationRPCs(t *testing.T) {
	if lease, decision, err := BeginUsage(context.Background(), &App{}, "fixed", 0); err == nil || lease != nil || decision.Allowed {
		t.Fatal("missing reservation callbacks granted execution")
	}
}

func TestUsageLeaseSettlementSurvivesDisconnectWithoutDoubleRefund(t *testing.T) {
	for _, loseResponse := range []bool{false, true} {
		t.Run(map[bool]string{false: "committed", true: "response lost"}[loseResponse], func(t *testing.T) {
			ctx, cancel := context.WithCancel(WithUser(context.Background(), User{ID: "alice"}))
			app := &App{}
			app.ReserveCredits = func(context.Context, string, string, int) (CreditReservation, error) {
				return CreditReservation{CreditDecision: CreditDecision{Allowed: true}, ID: "dummy", Maximum: 3}, nil
			}
			app.StartCredits = func(context.Context, string, string) (bool, error) { return true, nil }
			calls := 0
			app.FinishCredits = func(final context.Context, uid, id, outcome string, actual int) (CreditSettlement, error) {
				calls++
				if final.Err() != nil || uid != "alice" || id != "dummy" || outcome != "succeeded" || actual != 3 {
					t.Fatal("incorrect settlement")
				}
				if _, ok := final.Deadline(); !ok {
					t.Fatal("cleanup is not bounded")
				}
				if loseResponse {
					return CreditSettlement{}, errors.New("dummy transport error after commit")
				}
				return CreditSettlement{Settled: true, Charged: 3}, nil
			}
			lease, _, err := BeginUsage(ctx, app, "fixed", 0)
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			_, err = lease.Complete(3)
			if (err != nil) != loseResponse {
				t.Fatal(err)
			}
			if err := lease.Release(); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal("late release refunded or repeated a settlement", calls)
			}
		})
	}
}

func TestUsageLeaseCannotExecuteDeniedOrUnclaimedReservation(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		app := &App{}
		app.ReserveCredits = func(context.Context, string, string, int) (CreditReservation, error) {
			return CreditReservation{CreditDecision: CreditDecision{Allowed: allowed, Need: 3}, ID: "dummy", Maximum: 3}, nil
		}
		starts, releases := 0, 0
		app.StartCredits = func(context.Context, string, string) (bool, error) { starts++; return false, nil }
		app.FinishCredits = func(_ context.Context, _, _, outcome string, _ int) (CreditSettlement, error) {
			if outcome != "failed" {
				t.Fatal(outcome)
			}
			releases++
			return CreditSettlement{Settled: true}, nil
		}
		lease, decision, err := BeginUsage(context.Background(), app, "fixed", 0)
		if lease != nil || (err != nil) != allowed || decision.Allowed != allowed {
			t.Fatal("unexpected authorization")
		}
		if allowed && (starts != 1 || releases != 1) {
			t.Fatal("unclaimed execution was not released")
		}
		if !allowed && (starts != 0 || releases != 0) {
			t.Fatal("denial attempted execution")
		}
	}
}
