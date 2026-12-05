package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"kairotrade/internal/core"
)

var errNoBars = errors.New("no verified price bars")
var errFeedUnavailable = errors.New("market feed unavailable")
var errFeedEmpty = errors.New("market feed returned no bars for a known symbol")
var errOHLCVBudget = errors.New("OHLCV pass budget exhausted")

// The sidecar ends a history call within 19.5 s when at most one socket step stalls per attempt
// (attempts take the lock within 15 s, a stalled step ends by 17 s, the slowest measured fetch took
// 2.5 s); a shorter client timeout abandons a request that still holds the TradingView lock.
const feedCallTimeout = 20 * time.Second
const feedCallBudget = feedCallTimeout + 2*time.Second
const feedNegativeTTL = time.Hour

// The sidecar answers a refused or throttled session with 200 and no bars, never 429, so empty
// series-pass answers across feedEmptyTrip distinct roots in a row pause every history lane.
const feedEmptyKey = ohlcvPrefix + "feed:empty"
const feedEmptyTrip = 8
const feedEmptyTTL = 2 * time.Hour

// feedTripsKey counts the pauses in a row. Only a trip writes it, so the doubling resets 2 h after
// the last trip whatever answers come between, and the count outlives the 60-minute pause.
const feedTripsKey = ohlcvPrefix + "feed:empty:trips"

// feedRollbackKey hands a tripped streak's negative series and charged failures to the series pass.
const feedRollbackKey = ohlcvPrefix + "feed:empty:rollback"

// feedOutageKey marks a pause until an answer with bars ends it; feedRecoveredKey then has the series pass wake
// the series the outage backed off. The TTL matches the longest retry, the tiles' 24 hours.
const feedOutageKey = ohlcvPrefix + "feed:outage"
const feedRecoveredKey = ohlcvPrefix + "feed:recovered"
const feedOutageTTL = 24 * time.Hour

func (s *Service) pauseFeed(ctx context.Context, pause time.Duration) {
	_ = s.store().SetShared(ctx, feedPausedKey, true, pause)
	_ = s.store().SetShared(ctx, feedOutageKey, true, feedOutageTTL)
}

// seriesRefreshKey carries the series id of a call from refreshSeries.
type seriesRefreshKey struct{}

// streakSeries returns the series id when the call's answer speaks for the session: only a series-pass
// refresh of a default future or tile series does. Any signed-in reader can register other roots and intervals.
func streakSeries(ctx context.Context) (string, bool) {
	id, _ := ctx.Value(seriesRefreshKey{}).(string)
	return id, defaultSeries(id) || tileSeries(id)
}

type ohlcvWindowKey struct{}
type ohlcvWindow struct {
	started time.Time
	budget  time.Duration
}

func (s *Service) requestFits(ctx context.Context, wait, minimum time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < wait+minimum {
		return false
	}
	if window, ok := ctx.Value(ohlcvWindowKey{}).(ohlcvWindow); ok {
		elapsed := s.now().Sub(window.started) + wait + minimum
		if elapsed > window.budget || minimum == 0 && elapsed >= window.budget {
			return false
		}
	}
	return true
}

// The shared lease keeps the timestamp check and reservation atomic across API instances.
func (s *Service) reserveOHLCVRequest(ctx context.Context, key, setting, defaultInterval string, minimum time.Duration) (func(), error) {
	interval, err := time.ParseDuration(s.app.Get(setting, defaultInterval))
	if err != nil || interval <= 0 {
		interval, _ = time.ParseDuration(defaultInterval)
	}
	token, acquired, err := s.store().Acquire(ctx, key+":gate", max(90*time.Second, interval+feedCallBudget))
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, core.ErrCacheBusy
	}
	release := func() { _ = s.store().Release(context.WithoutCancel(ctx), key+":gate", token) }
	var last string
	if _, err = s.store().Get(ctx, key, &last); err != nil {
		release()
		return nil, err
	}
	wait := max(0, interval-s.now().Sub(parseISO(last)))
	if !s.requestFits(ctx, wait, minimum) {
		release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errOHLCVBudget
	}
	if wait > 0 {
		if err = s.ohlcvSleep(ctx, wait); err != nil {
			release()
			return nil, err
		}
	}
	if !s.requestFits(ctx, 0, minimum) {
		release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errOHLCVBudget
	}
	if err = s.store().SetShared(ctx, key, iso(s.now()), ohlcvTTL); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func feedSeenKey(in barInput) string {
	return ohlcvPrefix + "feed:seen:" + in.exchange + ":" + in.symbol
}

func defaultRoot(in barInput) bool { return slices.Contains(futuresSeries, in.exchange+":"+in.symbol) }

func feedNegativeKey(in barInput) string {
	return ohlcvPrefix + "feed:negative:" + in.exchange + ":" + in.symbol + ":" + in.interval
}

func (s *Service) feedBlocked(ctx context.Context, in barInput) error {
	if paused, err := s.store().Get(ctx, feedPausedKey, nil); err != nil {
		return err
	} else if paused {
		return core.ErrSourceCooldown
	}
	if defaultRoot(in) {
		return nil
	}
	if negative, err := s.store().Get(ctx, feedNegativeKey(in), nil); err != nil {
		return err
	} else if negative {
		return errNoBars
	}
	return nil
}

// All history callers share this lane, including probes, scheduled series and registry kicks.
func (s *Service) loadFeedBars(ctx context.Context, in barInput) (out M, err error) {
	if err := s.feedBlocked(ctx, in); err != nil {
		return nil, err
	}
	select {
	case s.feedGate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.feedGate }()
	if err := s.feedBlocked(ctx, in); err != nil {
		return nil, err
	}
	release, err := s.reserveOHLCVRequest(ctx, ohlcvPrefix+"feed:requestAt", "OHLCV_FEED_INTERVAL", "1s", feedCallBudget)
	if err != nil {
		return nil, err
	}
	defer release()
	if err = s.feedBlocked(ctx, in); err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, feedCallTimeout)
	defer cancel()
	var data M
	values := url.Values{"symbol": {in.symbol}, "exchange": {in.exchange}, "interval": {in.interval}, "n_bars": {strconv.Itoa(in.count)}}
	status, callErr := core.FetchJSON(callCtx, s.app.Client, http.MethodGet, s.sidecar("/history", values), map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "application/json"}, nil, &data)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Only feed-level failures count toward the feed alert: one symbol without data says nothing about the feed.
	defer func() {
		if errors.Is(err, errFeedUnavailable) || errors.Is(err, core.ErrSourceCooldown) {
			s.feedFailAt.Store(s.now().UnixNano())
		}
	}()
	unavailable := status >= 500 || (status == 0 && callErr != nil) || errors.Is(callCtx.Err(), context.DeadlineExceeded)
	failures := 0
	if unavailable {
		_, _ = s.store().Get(ctx, ohlcvPrefix+"feed:failures", &failures)
		failures++
	}
	if err = s.store().SetShared(ctx, ohlcvPrefix+"feed:failures", failures, 5*time.Minute); err != nil {
		return nil, err
	}
	if failures >= 3 {
		s.pauseFeed(ctx, 5*time.Minute)
		core.Logger(s.app).Warn("ohlcv_feed_paused")
	}
	if unavailable {
		return nil, fmt.Errorf("%w (status %d)", errFeedUnavailable, status)
	}
	// The sidecar does not send 429 today (a refusal arrives as an empty 200, see feedEmpty); kept for a future one.
	if status == http.StatusTooManyRequests {
		s.pauseFeed(ctx, 5*time.Minute)
		core.Logger(s.app).Warn("ohlcv_feed_paused", "status", status)
		return nil, core.ErrSourceCooldown
	}
	if status == http.StatusNotFound || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		return nil, s.feedNoBars(ctx, in, nil)
	}
	if callErr != nil {
		return nil, callErr
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("market feed status %d", status)
	}
	value := M{"bars": arr(data["bars"]), "source": "TradingView"}
	verified := mergeSeries(ohlcvSeries{}, value, max(in.count, 1), s.now(), false)
	if len(verified.T) == 0 {
		return nil, s.feedEmpty(ctx, in)
	}
	if _, ok := streakSeries(ctx); ok {
		_ = s.store().Delete(ctx, feedEmptyKey)
	}
	_ = s.store().SetShared(ctx, feedSeenKey(in), true, ohlcvTTL)
	if outage, _ := s.store().Get(ctx, feedOutageKey, nil); outage {
		_ = s.store().Delete(ctx, feedOutageKey)
		_ = s.store().SetShared(ctx, feedRecoveredKey, true, feedOutageTTL)
	}
	return verified.bars(in.count), nil
}

// feedEmptyStreak holds the roots that answered empty since the last answer with bars, the
// series ids whose negative keys the streak wrote, and one series id per failure refreshSeries charged.
type feedEmptyStreak struct {
	Roots    []string `json:"roots,omitempty"`
	Negative []string `json:"negative,omitempty"`
	Charged  []string `json:"charged,omitempty"`
}

// feedEmpty handles a 200 without bars. Repeats of one root count once, so a bad symbol never
// pauses; the eighth distinct root pauses for 5 minutes, doubling per trip to an hour. The
// caller holds the feed request gate, so the read-modify-write is serialized across instances.
func (s *Service) feedEmpty(ctx context.Context, in barInput) error {
	id, counted := streakSeries(ctx)
	if !counted {
		return s.feedNoBars(ctx, in, nil)
	}
	var streak feedEmptyStreak
	if _, err := s.store().Get(ctx, feedEmptyKey, &streak); err != nil {
		return err
	}
	if root := in.exchange + ":" + in.symbol; !slices.Contains(streak.Roots, root) {
		streak.Roots = append(streak.Roots, root)
	}
	if len(streak.Roots) >= feedEmptyTrip {
		trips := 0
		_, _ = s.store().Get(ctx, feedTripsKey, &trips)
		pause := min(time.Hour, 5*time.Minute<<min(trips, 4))
		s.pauseFeed(ctx, pause)
		// The refusal, not the symbols, emptied these roots: lift their hour-long lockout and failures.
		for _, id := range streak.Negative {
			_ = s.store().Delete(ctx, ohlcvPrefix+"feed:negative:"+id)
		}
		var rollback feedEmptyStreak
		_, _ = s.store().Get(ctx, feedRollbackKey, &rollback)
		rollback.Negative = append(rollback.Negative, streak.Negative...)
		rollback.Charged = append(rollback.Charged, streak.Charged...)
		_ = s.store().SetShared(ctx, feedRollbackKey, rollback, feedEmptyTTL)
		_ = s.store().SetShared(ctx, feedTripsKey, trips+1, feedEmptyTTL)
		_ = s.store().Delete(ctx, feedEmptyKey)
		core.Logger(s.app).Warn("ohlcv_feed_paused", "reason", "empty_streak", "roots", len(streak.Roots), "pause", pause.String())
		return core.ErrSourceCooldown
	}
	err := s.feedNoBars(ctx, in, &streak)
	streak.Charged = append(streak.Charged, id)
	if saveErr := s.store().SetShared(ctx, feedEmptyKey, streak, feedEmptyTTL); saveErr != nil {
		return saveErr
	}
	return err
}

// feedNoBars classifies a no-data answer. The sidecar documents empty results as a transient
// flake, so only a root that has never returned bars is negative-cached as an unknown symbol,
// and only while it is the one empty root of a streak (more roots point at the session instead).
func (s *Service) feedNoBars(ctx context.Context, in barInput, streak *feedEmptyStreak) error {
	if known, err := s.store().Get(ctx, feedSeenKey(in), nil); err != nil {
		return err
	} else if known || defaultRoot(in) || streak != nil && len(streak.Roots) > 1 {
		return errFeedEmpty
	}
	_ = s.store().SetShared(ctx, feedNegativeKey(in), true, feedNegativeTTL)
	if streak != nil {
		streak.Negative = append(streak.Negative, in.exchange+":"+in.symbol+":"+in.interval)
	}
	return errNoBars
}

func (s *Service) reserveDailyRequest(ctx context.Context) (func(), error) {
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil {
		return nil, err
	} else if stopped {
		return nil, core.ErrSourceCooldown
	}
	release, err := s.reserveOHLCVRequest(ctx, ohlcvPrefix+"requestAt", "OHLCV_REQUEST_INTERVAL", "2s", 0)
	if err != nil {
		return nil, err
	}
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || stopped {
		release()
		if err != nil {
			return nil, err
		}
		return nil, core.ErrSourceCooldown
	}
	return release, nil
}
