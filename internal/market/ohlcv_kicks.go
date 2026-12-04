package market

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type barKick struct {
	ID   string
	User core.User
	Long bool // runs ensureLongDailyBars instead of the 1y snapshot provider
}

func (k barKick) pending() string {
	if k.Long {
		return k.ID + ":long"
	}
	return k.ID
}

func (s *Service) enqueueKick(ctx context.Context, id string) bool {
	return s.enqueue(ctx, barKick{ID: id})
}

func (s *Service) enqueue(ctx context.Context, kick barKick) bool {
	user := core.UserFrom(ctx)
	if user.ID == "" {
		return false
	}
	s.kickMu.Lock()
	defer s.kickMu.Unlock()
	// A fetch for it is already queued or running: the reader is told to come back soon, without a second fetch.
	if s.kickPending[kick.pending()] {
		return true
	}
	slot := publicSlot(s.now(), time.Minute)
	if s.kickSlot != slot {
		s.kickSlot = slot
		s.kickCount = 0
		s.kickUsers = map[string]int{}
	}
	accepted := false
	kick.User = user
	if s.kickCount < 6 && s.kickUsers[user.ID] < 2 && !s.kickPending[kick.pending()] && s.kickReady(ctx, kick) {
		select {
		case s.kicks <- kick:
			s.kickCount++
			s.kickUsers[user.ID]++
			s.kickPending[kick.pending()] = true
			accepted = true
		default:
		}
	}
	slog.Debug("ohlcv_kick", "id", kick.pending(), "dropped", !accepted)
	return accepted
}

func (s *Service) kickProvider(ctx context.Context, id string) (publicProvider, int64, bool) {
	p := publicProvider{kindBars, publicSnapshotTTL, s.barIDs, s.fetchScheduledBars, nil}
	if s.canUseSeries(ctx, id) && !slices.Contains(s.publicEntries(ctx, registryLongBars, nil), id) {
		p.kind = "ohlcv-series"
		return p, publicSlot(s.now(), seriesCadenceFor(id, s.now())), true
	}
	return p, publicSlot(s.now()), false
}

// Admission reads reservations; the consumer owns all lease acquisition.
func (s *Service) kickReady(ctx context.Context, kick barKick) bool {
	id := kick.ID
	p, slot, series := s.kickProvider(ctx, id)
	if series {
		if paused, err := s.store().Get(ctx, feedPausedKey, nil); err != nil || paused {
			return false
		}
		if ready, _ := s.seriesDue(ctx, id, s.seriesIndex(ctx)[id]); !ready {
			return false
		}

	}
	if strings.HasPrefix(id, "US:") {
		parts := strings.Split(id, ":")
		if paused, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || paused {
			return false
		}
		if negative, err := s.store().Get(ctx, feedNegativeKey(barInput{parts[1], parts[0], parts[2], 0}), nil); err != nil || (negative && !s.provenTicker(ctx, parts[1])) {
			return false
		}
	}
	// ensureLongDailyBars holds its own lease and existence check, so the 1y attempt slot does not apply.
	if kick.Long {
		return true
	}
	key := publicKey(p.Kind(), id)
	var attempt M
	if _, err := s.store().Get(ctx, key+":attempt", &attempt); err != nil || int64(n(attempt["slot"])) >= slot {
		return false
	}
	if !strings.HasPrefix(id, "US:") {
		parts := strings.Split(id, ":")
		if err := s.feedBlocked(ctx, barInput{parts[1], parts[0], parts[2], 0}); err != nil {
			return false
		}
	}

	return true
}

// provenTicker: stored data shows the ticker exists, so a stale negative entry must not block it (the store cannot delete keys).
func (s *Service) provenTicker(ctx context.Context, ticker string) bool {
	if _, ok := s.dailySeries(ctx, ticker); ok {
		return true
	}
	ok, err := s.store().Get(ctx, longDailyKey(ticker), nil)
	return ok && err == nil
}

func (s *Service) syncKick(ctx context.Context, id string) {
	p, slot, series := s.kickProvider(ctx, id)
	if series {
		release, reserved := s.reservePublicItem(ctx, slot, p, id)
		if !reserved {
			return
		}
		defer release()
		s.syncSeriesOHLCV(ctx, id)
		return
	}
	s.syncPublicItem(ctx, slot, p, id)
}

func (s *Service) runKick(ctx context.Context, kick barKick) {
	defer s.completeKick(kick.pending())
	if !kick.Long {
		s.syncKick(ctx, kick.ID)
	} else if _, err := s.ensureLongDailyBars(ctx, strings.Split(kick.ID, ":")[1]); err != nil {
		slog.Warn("ohlcv_long_kick_failed", "id", kick.ID, "error", err)
	}
}

func (s *Service) completeKick(id string) {
	s.kickMu.Lock()
	defer s.kickMu.Unlock()
	delete(s.kickPending, id)
}

func (s *Service) runKicks(ctx context.Context) {
	var slot int64
	count := 0
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-s.kicks:
			workCtx := core.WithUser(ctx, item.User)
			if ctx.Err() != nil {
				s.completeKick(item.pending())
				return
			}
			current := publicSlot(s.now(), time.Minute)
			if current != slot {
				slot = current
				count = 0
			}
			if count >= 6 {
				slog.Debug("ohlcv_kick", "id", item.pending(), "dropped", true)
				s.completeKick(item.pending())
				continue
			}
			count++
			s.runKick(workCtx, item)
		}
	}
}
