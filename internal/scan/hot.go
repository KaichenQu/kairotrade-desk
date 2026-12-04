package scan

import (
	"context"
	"net/http"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

func hotKey(date string) string { return "public:scan:hot:v1:" + date }
func (s *Service) hotConfigured() bool {
	return s.app.Cache != nil && s.app.Get("APCA_API_KEY_ID", "") != "" && s.app.Get("APCA_API_SECRET_KEY", "") != "" && s.app.Get("FINNHUB_API_KEY", "") != ""
}
func (s *Service) hotUnavailable() {
	s.hotUnavailableOnce.Do(func() { core.Logger(s.app).Warn("hot_list_unavailable") })
}
func (s *Service) getHot(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Authorization")
	w.Header().Add("Vary", "Cookie")
	w.Header().Set("Cache-Control", "no-store")
	empty := func() { core.JSON(w, 200, map[string]any{"symbols": []HotSymbol{}}) }
	if !s.hotConfigured() {
		s.hotUnavailable()
		empty()
		return
	}
	day, err := DateAt(s.now())
	if err != nil {
		s.hotUnavailable()
		empty()
		return
	}
	for i := 0; i <= HotRetentionDays; i++ {
		var list HotList
		hit, err := s.app.Cache.Get(r.Context(), hotKey(day.AddDate(0, 0, -i).Format("2006-01-02")), &list)
		if err != nil {
			s.hotUnavailable()
			empty()
			return
		}
		if hit && s.now().Sub(list.GeneratedAt) < HotListTTL {
			if list.Symbols == nil {
				list.Symbols = []HotSymbol{}
			}
			if core.UserFrom(r.Context()).ID == "" && r.Header.Get("Authorization") == "" && r.Header.Get("Cookie") == "" {
				w.Header().Set("Cache-Control", "public, max-age=300")
			}
			core.JSON(w, 200, list)
			return
		}
	}
	empty()
}

// BuildHot is the dry-run path; it does not publish the list or request comments.
func (s *Service) BuildHot(ctx context.Context, day time.Time) (HotList, error) {
	if ctx.Err() != nil {
		return HotList{}, ctx.Err()
	}
	source, ok := s.source.(HotSource)
	if !ok || !s.hotConfigured() {
		return HotList{}, ErrUnavailable
	}
	day, err := TradeDate(day)
	if err != nil {
		return HotList{}, err
	}
	if _, open := market.EquityClose(day); !open {
		return HotList{}, ErrUnavailable
	}
	movers, err := source.Premarket(ctx, day)
	if err != nil {
		return HotList{}, err
	}
	if ctx.Err() != nil {
		return HotList{}, ctx.Err()
	}
	return HotList{Date: day.Format("2006-01-02"), GeneratedAt: s.now().UTC(), Symbols: SelectHot(movers)}, nil
}
func (s *Service) executeHot(ctx context.Context, day time.Time) (result HotList, resultErr error) {
	started := time.Now()
	defer func() {
		if resultErr != nil {
			core.Logger(s.app).Warn("scan_run_failed", "date", day.Format("2006-01-02"), "phase", "premarket", "class", scanFailureClass(resultErr), "attempt", runAttempt(ctx), "duration_ms", time.Since(started).Milliseconds())
		} else {
			core.Logger(s.app).Info("hot_list_complete", "date", result.Date, "symbols", len(result.Symbols), "duration_ms", time.Since(started).Milliseconds())
		}
	}()
	list, err := s.BuildHot(ctx, day)
	if err != nil {
		return HotList{}, err
	}
	if err = s.app.Cache.SetShared(ctx, hotKey(list.Date), list, HotListTTL); err != nil {
		return HotList{}, err
	}
	return list, nil
}
func (s *Service) ExecuteHot(ctx context.Context, day time.Time) (HotList, error) {
	if !s.hotConfigured() {
		s.hotUnavailable()
		return HotList{}, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, ComputeTimeout)
	defer cancel()
	key := "public:scan:execution:v1"
	deadline, _ := ctx.Deadline()
	token, acquired, err := s.app.Cache.Acquire(ctx, key, time.Until(deadline)+HotLeaseMargin)
	if err != nil {
		return HotList{}, err
	}
	if !acquired {
		return HotList{}, ErrBusy
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = s.app.Cache.Release(release, key, token)
	}()
	return s.executeHot(ctx, day)
}
func (s *Service) hasSlot(ctx context.Context, slot Slot) (bool, error) {
	if slot.Phase == "premarket" {
		return s.app.Cache.Get(ctx, hotKey(slot.Date), nil)
	}
	if _, pending, err := s.pendingRun(ctx, slot.Date, slot.Phase); err != nil || pending {
		return false, err
	}
	return s.store.HasRun(ctx, slot.Date, slot.Phase)
}
