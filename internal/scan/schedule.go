package scan

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

func ParseDate(raw string) (time.Time, error) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.Time{}, err
	}
	day, err := time.ParseInLocation("2006-01-02", raw, zone)
	if err != nil || day.Format("2006-01-02") != raw {
		return time.Time{}, errors.New("invalid scan date")
	}
	return day, nil
}

type Slot struct {
	Date  string
	Phase string
	At    time.Time
}

func DueSlots(now time.Time) []Slot {
	close, open := market.EquityClose(now)
	if !open {
		return nil
	}
	intraday, final := close.Add(-20*time.Minute), close.Add(20*time.Minute)
	date := close.Format("2006-01-02")
	if !now.Before(final) {
		return []Slot{{date, "final", final}}
	}
	if !now.Before(intraday) {
		return []Slot{{date, "intraday", intraday}}
	}
	regularOpen := dayStart(close).Add(EquityOpenMinute * time.Minute)
	premarket := regularOpen.Add(-HotLeadTime)
	if !now.Before(premarket) && now.Before(regularOpen) {
		return []Slot{{date, "premarket", premarket}}
	}
	return nil
}
func (s *Service) refresh(ctx context.Context) {
	day, err := DateAt(s.now())
	if err != nil {
		return
	}
	firstYear, lastYear := market.EquityCalendarYears()
	if day.Year() < firstYear || day.Year() > lastYear {
		s.calendarOnce.Do(func() { core.Logger(s.app).Warn("scan_calendar_unavailable", "year", day.Year()) })
		return
	}
	slots := DueSlots(s.now())
	seen := map[string]bool{}
	for _, slot := range slots {
		seen[slot.Date+":"+slot.Phase] = true
	}
	// Saved commentary can outlive its collection slot; recovery never calls a provider.
	for back := 0; back <= int(ScanMarkerTTL/(24*time.Hour)); back++ {
		date := day.AddDate(0, 0, -back).Format("2006-01-02")
		for _, phase := range []string{"intraday", "final"} {
			if seen[date+":"+phase] {
				continue
			}
			run, pending, e := s.pendingRun(ctx, date, phase)
			if e == nil && pending {
				slots = append(slots, Slot{date, phase, run.GeneratedAt})
			}
		}
	}
	for _, slot := range slots {
		if slot.Phase == "premarket" {
			if !s.hotConfigured() {
				s.hotUnavailable()
				continue
			}
		} else if !s.configured() {
			s.logUnavailable()
			continue
		}
		key := "public:scan:done:v1:" + slot.Date + ":" + slot.Phase
		hit, err := s.app.Cache.Get(ctx, key, nil)
		if err != nil {
			continue
		}
		if hit {
			if slot.Phase == "premarket" {
				continue
			}
			if _, pending, e := s.pendingRun(ctx, slot.Date, slot.Phase); e != nil || !pending {
				continue
			}
		}
		attemptKey := "public:scan:attempt:v1:" + slot.Date + ":" + slot.Phase
		if _, allowed, err := s.slotAttempt(ctx, attemptKey); err != nil || !allowed {
			continue
		}
		// A persisted run is the durable done marker, including after a lost cache write.
		exists, err := s.hasSlot(ctx, slot)
		if err != nil {
			s.logUnavailable()
			continue
		}
		if exists {
			_ = s.app.Cache.SetShared(ctx, key, true, ScanMarkerTTL)
			continue
		}
		// Recheck inside the execution lease to close the multi-instance read/acquire race.
		leaseKey := "public:scan:execution:v1"
		timeout, leaseTTL := ScanTimeout, ScanLeaseTTL
		if slot.Phase == "premarket" {
			timeout = min(ComputeTimeout, slot.At.Add(HotLeadTime).Sub(s.now()))
			leaseTTL = timeout + HotLeaseMargin
		}
		deadline := time.Now().Add(timeout)
		token, acquired, err := s.app.Cache.Acquire(ctx, leaseKey, leaseTTL)
		if err != nil || !acquired {
			continue
		}
		func() {
			defer func() {
				release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer cancel()
				_ = s.app.Cache.Release(release, leaseKey, token)
			}()
			exists, err = s.hasSlot(ctx, slot)
			if err != nil || exists {
				return
			}
			attempt, allowed, err := s.slotAttempt(ctx, attemptKey)
			if err != nil || !allowed {
				return
			}
			attempt.Count++
			attempt.NextAt = s.now().Add(ScanRetryDelay)
			// Persist before work: a crash still consumes its attempt and preserves the retry interval.
			if err = s.app.Cache.SetShared(ctx, attemptKey, attempt, ScanMarkerTTL); err != nil {
				return
			}
			day, err := ParseDate(slot.Date)
			if err != nil {
				return
			}
			runCtx, cancel := context.WithDeadline(context.WithValue(ctx, attemptContextKey{}, attempt.Count), deadline)
			defer cancel()
			if slot.Phase == "premarket" {
				_, err = s.executeHot(runCtx, day)
			} else {
				_, err = s.execute(runCtx, day, slot.Phase)
			}
			if err != nil {
				attempt.NextAt = s.now().Add(ScanRetryDelay)
				record, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				_ = s.app.Cache.SetShared(record, attemptKey, attempt, ScanMarkerTTL)
				stop()
				if attempt.Count == ScanMaxAttempts {
					core.Logger(s.app).Warn("scan_slot_abandoned", "date", slot.Date, "phase", slot.Phase, "attempts", attempt.Count)
				}
				return
			}
			_ = s.app.Cache.SetShared(ctx, key, true, ScanMarkerTTL)
		}()
	}
}
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.refresh(ctx)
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

func (s *Service) slotAttempt(ctx context.Context, key string) (slotAttempt, bool, error) {
	var attempt slotAttempt
	_, err := s.app.Cache.Get(ctx, key, &attempt)
	return attempt, attempt.Count < ScanMaxAttempts && !s.now().Before(attempt.NextAt), err
}
