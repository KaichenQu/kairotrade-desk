package accounts

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"time"
)

func (s *Service) creditPolicy() (cost, daily, imports int, err error) {
	cost, daily, imports = s.integer("DEEPSEEK_PIPS_PER_CALL", 3), s.integer("FREE_DEEPSEEK_PIPS_PER_DAY", 200), s.integer("FREE_AI_IMPORTS", 2)
	if cost < 1 || cost > 1_000_000 || daily < 0 || daily > 1_000_000 || imports < 0 || imports > 10_000 {
		err = errors.New("invalid credit policy")
	}
	return
}

func (s *Service) reserveCredits(ctx context.Context, uid, kind string, maximum int) (core.CreditReservation, error) {
	if kind == "metered_question" {
		return s.reserveMeteredQuestion(ctx, uid, maximum)
	}
	cost, daily, imports, err := s.creditPolicy()
	if err != nil {
		return core.CreditReservation{}, err
	}
	if kind == "fixed" || kind == "question" {
		maximum = cost
	}
	if maximum < 1 || maximum > 1_000_000 || (kind != "fixed" && kind != "question" && kind != "note_import") {
		return core.CreditReservation{}, errors.New("invalid reservation")
	}
	if uid == "" && s.creditPreview() {
		return core.CreditReservation{CreditDecision: core.CreditDecision{Allowed: true, WithinFree: true}, ID: "preview", Maximum: maximum}, nil
	}
	if uid == "" || !s.enabled() {
		return core.CreditReservation{}, errors.New("quota service is not configured")
	}
	id, err := newOperationID()
	if err != nil {
		return core.CreditReservation{}, err
	}
	v, err := s.rpc(ctx, "reserve_usage", map[string]any{"uid": uid, "operation": id, "usage_kind": kind,
		"maximum": maximum, "daily_limit": daily, "import_limit": imports})
	if err != nil {
		return core.CreditReservation{}, err
	}
	m := core.Object(v)
	allowed, ok := m["allowed"].(bool)
	if !ok {
		return core.CreditReservation{}, errors.New("invalid quota response")
	}
	decision := core.CreditDecision{Allowed: allowed}
	if !allowed {
		if m["code"] == "FREE_DAILY_EXHAUSTED" {
			reset, err := time.Parse(time.RFC3339, core.String(m["resetAt"]))
			if err != nil {
				return core.CreditReservation{}, errors.New("invalid quota denial")
			}
			decision.Code, decision.ResetAt = "FREE_DAILY_EXHAUSTED", reset.UTC().Format(time.RFC3339)
			return core.CreditReservation{CreditDecision: decision}, nil
		}
		if m["code"] != nil {
			return core.CreditReservation{}, errors.New("credit operation is pending")
		}
		balance, a := creditNumber(m["balance"])
		need, b := creditNumber(m["need"])
		if a != nil || b != nil || balance < 0 || need < 1 || need > 1_000_000 {
			return core.CreditReservation{}, errors.New("invalid quota denial")
		}
		decision.Balance, decision.Need = balance, int(need)
		return core.CreditReservation{CreditDecision: decision}, nil
	}
	free, ok := m["withinFree"].(bool)
	reserved, err := creditNumber(m["maximum"])
	if !ok || err != nil || reserved != float64(maximum) || m["id"] != id || m["state"] != "reserved" {
		return core.CreditReservation{}, errors.New("invalid quota reservation")
	}
	decision.WithinFree = free
	return core.CreditReservation{CreditDecision: decision, ID: id, Maximum: maximum}, nil
}

func (s *Service) reserveMeteredQuestion(ctx context.Context, uid string, maximum int) (core.CreditReservation, error) {
	if maximum < 1 || maximum > 1_000_000_000_000 || uid == "" || !s.enabled() {
		return core.CreditReservation{}, errors.New("metered credits unavailable")
	}
	id, err := newOperationID()
	if err != nil {
		return core.CreditReservation{}, err
	}
	v, err := s.rpc(ctx, "reserve_metered_question", map[string]any{"uid": uid, "operation": id, "maximum_units": maximum})
	if err != nil {
		return core.CreditReservation{}, err
	}
	m := core.Object(v)
	version, versionErr := creditUnits(m["unitVersion"])
	allowed, allowedOK := m["allowed"].(bool)
	if versionErr != nil || version != 1 || !allowedOK {
		return core.CreditReservation{}, errors.New("invalid metered reservation response")
	}
	if !allowed {
		if m["code"] != nil {
			return core.CreditReservation{}, errors.New("credit operation is pending")
		}
		balance, a := creditUnits(m["balanceUnits"])
		need, b := creditUnits(m["needUnits"])
		if a != nil || b != nil || balance < 0 || need != int64(maximum) {
			return core.CreditReservation{}, errors.New("invalid metered denial")
		}
		return core.CreditReservation{CreditDecision: core.CreditDecision{Balance: float64(balance) / 10_000_000,
			Need: int((need + 9_999_999) / 10_000_000), BalanceUnits: balance, NeedUnits: need}}, nil
	}
	free, freeOK := m["withinFree"].(bool)
	reserved, reservedErr := creditUnits(m["maximum"])
	if !freeOK || reservedErr != nil || reserved != int64(maximum) || m["id"] != id || m["state"] != "reserved" {
		return core.CreditReservation{}, errors.New("invalid metered reservation")
	}
	return core.CreditReservation{CreditDecision: core.CreditDecision{Allowed: true, WithinFree: free}, ID: id, Maximum: maximum}, nil
}

func (s *Service) startCredits(ctx context.Context, uid, id string) (bool, error) {
	if uid == "" && id == "preview" && s.creditPreview() {
		return true, nil
	}
	if uid == "" || !s.enabled() {
		return false, errors.New("quota service is not configured")
	}
	v, err := s.rpc(ctx, "start_usage", map[string]any{"uid": uid, "operation": id})
	if err != nil {
		return false, err
	}
	started, ok := v.(bool)
	if !ok {
		return false, errors.New("invalid execution response")
	}
	return started, nil
}

func (s *Service) finishCredits(ctx context.Context, uid, id, outcome string, actual int) (core.CreditSettlement, error) {
	if uid == "" && id == "preview" && s.creditPreview() {
		return core.CreditSettlement{Settled: outcome != "unknown"}, nil
	}
	if uid == "" || !s.enabled() {
		return core.CreditSettlement{}, errors.New("quota service is not configured")
	}
	v, err := s.rpc(ctx, "finish_usage", map[string]any{"uid": uid, "operation": id, "outcome": outcome, "actual": actual})
	if err != nil {
		return core.CreditSettlement{}, err
	}
	m := core.Object(v)
	settled, ok := m["settled"].(bool)
	if !ok {
		return core.CreditSettlement{}, errors.New("invalid settlement response")
	}
	if !settled {
		return core.CreditSettlement{}, nil
	}
	charged, err := creditNumber(m["charged"])
	if err != nil || charged < 0 || charged > 1_000_000 {
		return core.CreditSettlement{}, errors.New("invalid settlement charge")
	}
	return core.CreditSettlement{Settled: true, Charged: int(charged)}, nil
}

func (s *Service) finishMeteredCredits(ctx context.Context, uid, id, outcome string, actual int) (core.CreditSettlement, error) {
	if uid == "" || !s.enabled() || actual < 0 || actual > 1_000_000_000_000 {
		return core.CreditSettlement{}, errors.New("metered credits unavailable")
	}
	v, err := s.rpc(ctx, "finish_metered_question", map[string]any{"uid": uid, "operation": id,
		"outcome": outcome, "charged_units": actual})
	if err != nil {
		return core.CreditSettlement{}, err
	}
	m := core.Object(v)
	version, versionErr := creditUnits(m["unitVersion"])
	settled, settledOK := m["settled"].(bool)
	if versionErr != nil || version != 1 || !settledOK {
		return core.CreditSettlement{}, errors.New("invalid metered settlement response")
	}
	if !settled {
		return core.CreditSettlement{}, nil
	}
	charged, chargeErr := creditUnits(m["chargedUnits"])
	if chargeErr != nil || charged < 0 || charged > int64(actual) {
		return core.CreditSettlement{}, errors.New("invalid metered charge")
	}
	return core.CreditSettlement{Settled: true, Charged: int(charged)}, nil
}
