package accounts

import (
	"context"
	"errors"
)

func (s *Service) currentPlan(ctx context.Context, uid string) (string, error) {
	if uid == "" {
		return "", errors.New("plan authentication required")
	}
	state, err := s.creditState(ctx, uid)
	if err != nil {
		return "", err
	}
	return state["plan"].(string), nil
}
func (s *Service) reservePlanStrong(ctx context.Context, uid string) (string, int, error) {
	if uid == "" || !s.enabled() {
		return "", 0, errors.New("plan quota unavailable")
	}
	id, err := newOperationID()
	if err != nil {
		return "", 0, err
	}
	value, err := s.rpc(ctx, "reserve_plan_strong", map[string]any{"uid": uid, "operation": id})
	if err != nil {
		return "", 0, err
	}
	remaining, err := creditNumber(value)
	if err != nil || remaining < -1 || remaining >= planStrongDaily {
		return "", 0, errors.New("invalid plan quota")
	}
	if remaining == -1 {
		return "", -1, nil
	}
	return id, int(remaining), nil
}
func (s *Service) releasePlanStrong(ctx context.Context, uid, id string) error {
	_, err := s.rpc(ctx, "release_plan_strong", map[string]any{"uid": uid, "operation": id})
	return err
}
