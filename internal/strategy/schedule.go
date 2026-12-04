package strategy

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"kairotrade/internal/scan"
)

// DueSlot is the latest scheduled half-hour slot today, including the close + 17 minutes.
func DueSlot(now time.Time) (time.Time, bool) {
	close, ok := market.EquityClose(now)
	if !ok {
		return time.Time{}, false
	}
	first := time.Date(close.Year(), close.Month(), close.Day(), 10, 17, 0, 0, close.Location())
	last := close.Add(17 * time.Minute)
	if now.Before(first) {
		return time.Time{}, false
	}
	if now.After(last) {
		return last, true
	}
	return first.Add(now.Sub(first) / (30 * time.Minute) * (30 * time.Minute)), true
}
func needsRun(rows []Strategy, due time.Time) bool {
	for _, row := range rows {
		if row.Status == "active" && (row.LastRunAt == nil || row.LastRunAt.Before(due)) {
			return true
		}
	}
	return false
}
func startupDue(now time.Time) (time.Time, bool) {
	close, ok := market.EquityClose(now)
	if !ok {
		return time.Time{}, false
	}
	open := time.Date(close.Year(), close.Month(), close.Day(), 9, 30, 0, 0, close.Location())
	if now.Before(open) {
		return time.Time{}, false
	}
	return now.Add(-30 * time.Minute), true
}
func (s *Service) refresh(ctx context.Context, startup bool) {
	if !s.configured() {
		s.logUnavailable()
		return
	}
	now := s.now()
	lateRetry := false
	due, ok := DueSlot(now)
	slot := due.Format("2006-01-02:15:04")
	if startup {
		if extra, opened := startupDue(now); opened && (!ok || extra.After(due)) {
			due = extra
			ok = true
			close, _ := market.EquityClose(now)
			slot = close.Format("2006-01-02") + ":startup"
		}
	} else {
		close, open := market.EquityClose(now)
		if !open {
			return
		}
		lateRetry = now.After(close.Add(18 * time.Minute))
	}
	if !ok {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	key := "public:strategies:execution:v1"
	token, acquired, err := s.app.Cache.Acquire(runCtx, key, leaseTTL)
	if err != nil || !acquired {
		return
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = s.app.Cache.Release(release, key, token)
	}()
	attemptKey := "public:strategies:attempt:v1:" + slot
	var attempt slotAttempt
	if _, err = s.app.Cache.Get(runCtx, attemptKey, &attempt); err != nil {
		return
	}
	// After the scheduled interval, only an already-attempted slot may retry.
	if lateRetry && attempt.Count == 0 {
		return
	}
	if attempt.Count >= scan.ScanMaxAttempts || now.Before(attempt.NextAt) {
		return
	}
	// Store the attempt before reads or work so crashes consume their retry budget too.
	attempt.Count++
	attempt.NextAt = now.Add(scan.ScanRetryDelay)
	if err = s.app.Cache.SetShared(runCtx, attemptKey, attempt, scan.ScanMarkerTTL); err != nil {
		return
	}
	started := time.Now()
	rows, err := s.store.List(runCtx)
	if err != nil {
		s.logUnavailable()
		core.Logger(s.app).Warn("strategy_run_failed", "slot", slot, "attempt", attempt.Count, "duration_ms", time.Since(started).Milliseconds(), "class", failureClass("store", err))
		return
	}
	if !needsRun(rows, due) {
		return
	}
	runCtx = context.WithValue(runCtx, strategyAttemptKey{}, strategyAttempt{Slot: due, Name: slot, Final: attempt.Count == scan.ScanMaxAttempts})
	stats, err := s.execute(runCtx)
	if err != nil {
		core.Logger(s.app).Warn("strategy_run_failed", "slot", slot, "attempt", attempt.Count, "duration_ms", time.Since(started).Milliseconds(), "class", failureClass("run", err))
		attempt.NextAt = s.now().Add(scan.ScanRetryDelay)
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_ = s.app.Cache.SetShared(record, attemptKey, attempt, scan.ScanMarkerTTL)
		cancel()
		if attempt.Count == scan.ScanMaxAttempts {
			core.Logger(s.app).Warn("strategy_slot_abandoned", "slot", slot, "attempts", attempt.Count)
		}
		return
	}
	core.Logger(s.app).Info("strategy_run_complete", "slot", slot, "attempt", attempt.Count, "duration_ms", time.Since(started).Milliseconds(), "strategies", stats.Strategies, "symbols", stats.Symbols, "skipped", stats.Skipped, "errors", stats.Errors)
}
func (s *Service) Run(ctx context.Context) {
	if !s.configured() {
		s.logUnavailable()
		return
	}
	// Retry a missing migration or transient seed error without stopping other workers.
	seeded := false
	startup := true
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if !seeded {
			if err := s.store.Seed(ctx, CoreV2()); err != nil {
				s.logUnavailable()
			} else {
				seeded = true
			}
		}
		if seeded {
			s.refresh(ctx, startup)
			startup = false
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type slotAttempt struct {
	Count  int       `json:"count"`
	NextAt time.Time `json:"nextAt"`
}

func failureClass(stage string, err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	if errors.Is(err, ErrUnavailable) || errors.Is(err, scan.ErrUnavailable) {
		return "unavailable"
	}
	return stage
}

type strategyAttemptKey struct{}
type strategyAttempt struct {
	Name  string
	Slot  time.Time
	Final bool
}
