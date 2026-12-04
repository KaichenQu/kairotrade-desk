package market

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func publicErrorClass(err error) string {
	switch {
	case err == nil:
		return "empty"
	case errors.Is(err, errOHLCVRateLimited), errors.Is(err, errSparkRateLimited):
		return "rate_limited"
	case errors.Is(err, core.ErrCircuitOpen):
		return "circuit_open"
	case errors.Is(err, core.ErrSourceCooldown):
		return "cooldown"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, errDailyUnknown):
		return "not_found"
	default:
		return "upstream"
	}
}

func (s *Service) stopYahoo(ctx context.Context, lane string, err error) {
	cached := s.store().SetShared(context.WithoutCancel(ctx), ohlcvPrefix+"stopped", true, 15*time.Minute) == nil
	core.Logger(s.app).Warn("yahoo_stopped", "lane", lane, "error_class", publicErrorClass(err), "seconds", 900, "cached", cached)
}

// Persist the cursor so ten-minute failure retries cannot starve the tail of a slow pass.
func (s *Service) syncYahooPass(ctx context.Context, slot int64, p Provider) {
	const budget = 30 * time.Second
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	started := time.Now()
	ctx = context.WithValue(ctx, ohlcvWindowKey{}, ohlcvWindow{s.now(), budget})
	attempted := 0
	stopped := ""
	ids := p.IDs(ctx)
	var last string
	defer func() {
		if attempted > 0 || stopped != "" {
			fields := []any{"lane", p.Kind(), "duration_ms", min(time.Since(started).Milliseconds(), int64(budget/time.Millisecond)), "ids", attempted, "stopped", stopped}
			if p.Kind() == kindSpark {
				fields = append(fields, "scheduled_ids", ids, "cursor_last", last)
			}
			core.Logger(s.app).Info("public_quote_pass", fields...)
		}
	}()
	cursorKey := publicKey("cursor", p.Kind())
	if _, err := s.store().Get(ctx, cursorKey, &last); err != nil {
		return
	}
	start := slices.Index(ids, last) + 1
	for offset := range ids {
		id := ids[(start+offset)%len(ids)]
		if !s.requestFits(ctx, 0, 6*time.Second) {
			stopped = "budget"
			return
		}
		if marked, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || marked {
			if marked {
				stopped = "marker"
			}
			return
		}
		if s.syncPublicItem(ctx, slot, p, id) {
			attempted++
		}
		if s.store().SetShared(context.WithoutCancel(ctx), cursorKey, id, publicRegistryTTL) != nil {
			return
		}
		last = id
	}
}

func (s *Service) fetchScheduledSpark(ctx context.Context, id string) (M, error) {
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil {
		return nil, err
	} else if stopped {
		return nil, core.ErrSourceCooldown
	}
	ticker, rangeName, _ := strings.Cut(id, ":")
	client := s.app.Upstream().Client(s.app.Client, core.UpstreamCall{SkipRateLimitRetry: true})
	value, err := s.loadSparkWithClient(ctx, client, []string{ticker}, rangeName, "1d")
	if errors.Is(err, errSparkRateLimited) || errors.Is(err, core.ErrCircuitOpen) {
		s.stopYahoo(ctx, "spark_scheduled", err)
	}
	return value, err
}
