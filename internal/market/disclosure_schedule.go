package market

import (
	"context"
	"log/slog"
	"time"
)

// RunDisclosureRefresh updates shared snapshots at 00:00 and 12:00 UTC.
// A restart catches up the current window without replaying completed attempts.
func (s *Service) RunDisclosureRefresh(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		s.refreshScheduledDisclosures(ctx)
		s.refreshScheduledAgentWatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) refreshScheduledDisclosures(ctx context.Context) {
	slot := s.now().UTC().Truncate(12 * time.Hour).UnixMilli()
	for _, dataset := range []string{"congress", "insiders", "offexchange"} {
		if ctx.Err() != nil {
			return
		}
		key := "quiver:scheduled:v1:" + dataset
		done := s.cachedMap(ctx, key)
		saved := s.cachedMap(ctx, dataKey(dataset))
		if int64(n(done["slot"])) >= slot || int64(n(saved["at"])) >= slot {
			continue
		}
		result := s.getDisclosure(ctx, disclosureInput{dataset, "", true, "zh"})
		code := str(result["code"])
		// Respect shared host pacing and retry reservations without recording an attempt.
		if code == "CACHE_UNAVAILABLE" || code == "SOURCE_BUSY" || code == "SOURCE_COOLDOWN" || ctx.Err() != nil {
			continue
		}
		if code == "" && int64(n(s.cachedMap(ctx, dataKey(dataset))["at"])) < slot {
			continue
		}
		if s.store().SetShared(ctx, key, M{"slot": slot}, retention) == nil {
			slog.Info("disclosure_refresh", "dataset", dataset, "slot", slot, "status", result["status"])
		}
	}
}
