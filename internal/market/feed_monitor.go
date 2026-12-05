package market

import (
	"context"
	"net/http"
	"time"

	"kairotrade/internal/core"
)

// The feed alert needs feedAlertAfter of continuous trouble; a feed-level history failure counts as trouble for
// feedFailRecent, so one timeout followed by a quiet night does not keep it.
const feedAlertAfter = 15 * time.Minute
const feedFailRecent = 5 * time.Minute

// A feed that keeps restarting reads healthy for a while after each start, so feedRestarts counts the starts
// instead: feedRestartAlert of them inside feedRestartWindow, wide enough for an hourly loop. One deploy is one
// restart. feedRestartsKey keeps the count and the last startedAt across API restarts (every main push deploys).
const feedRestartAlert = 3
const feedRestartWindow = 6 * time.Hour
const feedRestartsKey = ohlcvPrefix + "feed:restarts"

type feedRestarts struct {
	StartedAt string      `json:"startedAt,omitempty"`
	Times     []time.Time `json:"times,omitempty"`
}

// feedMonitor is the monitor's state; only the restarts outlive the process.
type feedMonitor struct {
	unhealthySince time.Time
	pausedAt       time.Time // the last check that found the feed lanes paused
	restarts       feedRestarts
}

func (s *Service) newFeedMonitor(ctx context.Context) *feedMonitor {
	m := &feedMonitor{}
	_, _ = s.store().Get(ctx, feedRestartsKey, &m.restarts)
	return m
}

// RunFeedMonitor checks the feed every minute and raises the feed and feedRestarts alerts that /readyz lists.
func (s *Service) RunFeedMonitor(ctx context.Context) {
	if s.app.Get("TV_SERVICE_URL", "") == "" {
		<-ctx.Done() // no feed configured: nothing to watch, and returning would make RunWorker restart this
		return
	}
	monitor := s.newFeedMonitor(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.checkFeed(ctx, monitor)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// checkFeed counts the feed unhealthy when its health check fails or reports degraded, or when a history call
// found it unavailable or paused within feedFailRecent, or while the feed lanes are paused and for feedFailRecent
// after: the pause and the failure that set it expire together, and the resumed lanes may call only after this
// check, so a long history outage keeps one clock across pause cycles. A new startedAt is a restart.
func (s *Service) checkFeed(ctx context.Context, m *feedMonitor) {
	var health M
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err := core.FetchJSON(callCtx, s.app.Client, http.MethodGet, s.sidecar("/health", nil), nil, nil, &health)
	cancel()
	if ctx.Err() != nil {
		return
	}
	now := s.now()
	if paused, _ := s.store().Get(ctx, feedPausedKey, nil); paused {
		m.pausedAt = now
	}
	unhealthy := err != nil || health["state"] == "degraded" || now.Sub(time.Unix(0, s.feedFailAt.Load())) < feedFailRecent || now.Sub(m.pausedAt) < feedFailRecent
	if !unhealthy {
		m.unhealthySince = time.Time{}
	} else if m.unhealthySince.IsZero() {
		m.unhealthySince = now
	}
	s.app.SetAlert("feed", unhealthy && now.Sub(m.unhealthySince) >= feedAlertAfter)
	r := &m.restarts
	changed := false
	if started := str(health["startedAt"]); err == nil && started != "" && started != r.StartedAt {
		if r.StartedAt != "" {
			r.Times = append(r.Times, now)
		}
		r.StartedAt, changed = started, true
	}
	recent := []time.Time{}
	for _, at := range r.Times {
		if now.Sub(at) < feedRestartWindow {
			recent = append(recent, at)
		}
	}
	changed = changed || len(recent) != len(r.Times)
	r.Times = recent
	if changed {
		_ = s.store().SetShared(ctx, feedRestartsKey, r, feedRestartWindow)
	}
	s.app.SetAlert("feedRestarts", len(r.Times) >= feedRestartAlert)
}
