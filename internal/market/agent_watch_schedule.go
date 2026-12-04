package market

import (
	"context"
	"log/slog"
)

// refreshScheduledAgentWatch runs from the disclosure minute ticker; each enabled source refreshes once per Cadence slot.
func (s *Service) refreshScheduledAgentWatch(ctx context.Context) {
	for _, src := range agentSources {
		if ctx.Err() != nil {
			return
		}
		if !src.Enabled(s) {
			continue
		}
		slot := s.now().UTC().Truncate(src.Cadence).UnixMilli()
		key := "agentwatch:scheduled:v1:" + src.ID
		done := s.cachedMap(ctx, key)
		saved, _ := s.agentCached(ctx, src.ID)
		if int64(n(done["slot"])) >= slot || (saved != nil && saved.At >= slot) {
			continue
		}
		load := s.getAgentWatch(ctx, src, true)
		// Respect shared host pacing and retry reservations without recording an attempt.
		if load.code == "CACHE_UNAVAILABLE" || load.code == "SOURCE_BUSY" || load.code == "SOURCE_COOLDOWN" || ctx.Err() != nil {
			continue
		}
		if load.code == "" && (load.saved == nil || load.saved.At < slot) {
			continue
		}
		if s.store().SetShared(ctx, key, M{"slot": slot}, retention) == nil {
			slog.Info("agent_watch_refresh", "source", src.ID, "slot", slot, "code", load.code)
		}
	}
}
