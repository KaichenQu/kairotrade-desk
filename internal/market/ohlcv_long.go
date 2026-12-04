package market

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const longDailyBudget = 30 * time.Second
const longDueKey = ohlcvPrefix + "long:due"

// A recheck lands a few minutes after the phase point, so clock skew cannot find a snapshot about to expire and wait a week.
const longDailyGrace = 5 * time.Minute

// longDailyPhase is the time until the ticker's fixed hour of the week, so a first-fill burst does not all expire together.
func longDailyPhase(ticker string, now time.Time) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(ticker))
	phase := time.Duration(h.Sum32()%168) * time.Hour
	return (phase - time.Duration(now.UnixNano()%int64(longDailyTTL)) + longDailyTTL) % longDailyTTL
}

// longDailyDue lists the public store universe (never the owner watchlist or registry ids) whose snapshot check is due.
func (s *Service) longDailyDue(ctx context.Context) (map[string]string, []string, error) {
	due := map[string]string{}
	if _, err := s.store().Get(ctx, longDueKey, &due); err != nil {
		return nil, nil, err
	}
	pending := []string{}
	for _, ticker := range slices.Concat(homeDailyUniverse(), dailyUniverse, leaderTickers(), hotUniverse) {
		if !strings.HasSuffix(ticker, "=F") && !slices.Contains(pending, ticker) && !s.now().Before(parseISO(due[ticker])) {
			pending = append(pending, ticker)
		}
	}
	return due, pending, nil
}

// prewarmLongDaily fills missing five-year snapshots once the current slot's first round is done. It does not wait for
// retries: they sit an hour apart, and one dead ticker would otherwise hold the pre-warm back three hours every night.
func (s *Service) prewarmLongDaily(ctx context.Context) {
	at := expectedDailyPass(s.now())
	if at.IsZero() {
		return
	}
	status := M{}
	if _, err := s.store().Get(ctx, ohlcvPrefix+"status", &status); err != nil || status["backfilledAt"] == nil {
		return
	}
	if ready, err := s.dailyFirstRoundDone(ctx, at.Format("2006-01-02")); err != nil || !ready {
		return
	}
	if _, pending, err := s.longDailyDue(ctx); err != nil || len(pending) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, longDailyBudget)
	defer cancel()
	started := s.now()
	ctx = context.WithValue(ctx, ohlcvWindowKey{}, ohlcvWindow{started, longDailyBudget})
	lock := ohlcvPrefix + "long:lock"
	token, acquired, err := s.store().Acquire(ctx, lock, 90*time.Second)
	if err != nil || !acquired {
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), lock, token)
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || stopped {
		return
	}
	// Re-read under the lock: another instance may have just finished a pass.
	due, pending, err := s.longDailyDue(ctx)
	if err != nil || len(pending) == 0 {
		return
	}
	// The counts partition due: filled + present + missing + skipped_stop + skipped_budget.
	filled, present, checked, halted := 0, 0, 0, false
	for _, ticker := range pending {
		if !s.requestFits(ctx, 0, 0) {
			break
		}
		fetched, err := s.ensureLongDailyBars(ctx, ticker)
		now := s.now()
		if errors.Is(err, errOHLCVBudget) || errors.Is(err, core.ErrCacheBusy) || ctx.Err() != nil {
			break
		}
		// fetchDailyOHLCV already set the shared stop for a 429 or open circuit; a cooldown means it is set.
		if errors.Is(err, core.ErrSourceCooldown) || errors.Is(err, errOHLCVRateLimited) || errors.Is(err, core.ErrCircuitOpen) {
			halted = true
			break
		}
		switch {
		case err == nil:
			if fetched {
				filled++
			} else {
				present++
			}
			due[ticker] = iso(now.Add(longDailyPhase(ticker, now) + longDailyGrace))
		case errors.Is(err, errDailyUnknown):
			due[ticker] = iso(now.Add(longDailyTTL))
		default:
			due[ticker] = iso(now.Add(time.Hour))
		}
		checked++
		if checked%5 == 0 && s.store().SetShared(ctx, longDueKey, due, ohlcvTTL) != nil {
			return
		}
	}
	if checked%5 != 0 && s.store().SetShared(ctx, longDueKey, due, ohlcvTTL) != nil {
		return
	}
	stopped, budget := 0, len(pending)-checked
	if halted {
		stopped, budget = budget, 0
	}
	slog.Info("ohlcv_long_daily_pass", "due", len(pending), "filled", filled, "present", present, "missing", checked-filled-present, "skipped_stop", stopped, "skipped_budget", budget, "ms", s.now().Sub(started).Milliseconds())
}
