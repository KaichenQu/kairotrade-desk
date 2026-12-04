package core

import (
	"context"
	"errors"
	"time"
)

type CreditReservation struct {
	CreditDecision
	ID      string
	Maximum int
}

type CreditSettlement struct {
	Settled bool
	Charged int
}

// CreditLease owns one model execution. A lost settlement response must never
// fall through to a compensating refund: the database may have committed it.
type CreditLease struct {
	app         *App
	uid         string
	kind        string
	reservation CreditReservation
	terminal    bool
}

func BeginUsage(ctx context.Context, app *App, kind string, maximum int) (*CreditLease, CreditDecision, error) {
	if app.ReserveCredits == nil || app.StartCredits == nil || app.FinishCredits == nil {
		return nil, CreditDecision{}, errors.New("credit reservations are unavailable")
	}
	if kind == "metered_question" && app.FinishMeteredCredits == nil {
		return nil, CreditDecision{}, errors.New("metered settlement is unavailable")
	}
	uid := UserFrom(ctx).ID
	reservation, err := app.ReserveCredits(ctx, uid, kind, maximum)
	if err != nil || !reservation.Allowed {
		return nil, reservation.CreditDecision, err
	}
	if reservation.ID == "" || reservation.Maximum <= 0 {
		return nil, CreditDecision{}, errors.New("invalid credit reservation")
	}
	lease := &CreditLease{app: app, uid: uid, kind: kind, reservation: reservation}
	started, err := app.StartCredits(ctx, uid, reservation.ID)
	if err != nil || !started {
		// No local model request has started, even if the start RPC response was
		// lost. A failed cleanup leaves a durable hold rather than granting credit.
		_ = lease.Release()
		return nil, reservation.CreditDecision, errors.New("credit execution could not start")
	}
	return lease, reservation.CreditDecision, nil
}

func (l *CreditLease) Maximum() int { return l.reservation.Maximum }

func (l *CreditLease) finish(outcome string, actual int) (CreditSettlement, error) {
	if l.terminal {
		return CreditSettlement{}, errors.New("credit lease already finalized")
	}
	l.terminal = true
	// User disconnects must not cancel settlement/refund. This context has no
	// request credentials; the authenticated owner was captured at reservation.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if l.kind == "metered_question" {
		return l.app.FinishMeteredCredits(ctx, l.uid, l.reservation.ID, outcome, actual)
	}
	return l.app.FinishCredits(ctx, l.uid, l.reservation.ID, outcome, actual)
}

func (l *CreditLease) Complete(actual int) (CreditSettlement, error) {
	result, err := l.finish("succeeded", actual)
	if err == nil && !result.Settled {
		err = errors.New("credit settlement is pending")
	}
	return result, err
}

func (l *CreditLease) Pending() error {
	_, err := l.finish("unknown", 0)
	return err
}

func (l *CreditLease) Release() error {
	if l.terminal {
		return nil
	}
	result, err := l.finish("failed", 0)
	if err == nil && !result.Settled {
		return errors.New("credit release is pending")
	}
	return err
}
