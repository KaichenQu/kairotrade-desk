package market

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const seriesKeep = 600

// maxScheduledSeries caps the futures and owner series only; the tile series follow it uncapped.
const maxScheduledSeries = 48

// seriesBudget fits the 10 s watchlist read, one other lane's call on the feed gate and one call of its own.
const seriesBudget = 60 * time.Second

// tileCallsPerPass spreads the tile fill to about one call every 5 s whatever the sidecar latency.
const tileCallsPerPass = 12

// tileDeadEmpties empty answers in a row since a tile's last success mean a daily retry, trips or not.
const tileDeadEmpties = 12
const seriesLock = ohlcvPrefix + "intraday:lock"
const seriesIndexKey = ohlcvPrefix + "index"
const feedPausedKey = ohlcvPrefix + "feed:paused"

type seriesEntry struct {
	PendingAt     string      `json:"pendingAt,omitempty"`
	Watchlist     [][2]string `json:"watchlist,omitempty"`
	VerifiedRoots []string    `json:"verifiedRoots,omitempty"`
	CheckedAt     string      `json:"checkedAt,omitempty"`
	FullAt        string      `json:"fullAt,omitempty"`
	Negative      bool        `json:"negative,omitempty"`
	Capped        bool        `json:"capped,omitempty"`
	At            string      `json:"at"`
	LastT         int64       `json:"lastT"`
	N             int         `json:"n"`
	Fails         int         `json:"fails"`
	Empties       int         `json:"empties,omitempty"` // a tile's empty answers since its last success; never rolled back
	RetryAt       string      `json:"retryAt"`
}

type ohlcvIndex map[string]seriesEntry

func (s *Service) seriesIndex(ctx context.Context) ohlcvIndex {
	index := ohlcvIndex{}
	_, _ = s.store().Get(ctx, seriesIndexKey, &index)
	return index
}

func defaultSeries(id string) bool {
	parts := strings.Split(id, ":")
	return len(parts) == 3 && slices.Contains(futuresSeries, parts[0]+":"+parts[1]) && slices.Contains(storedTimeframes, parts[2])
}

func seriesIDsFrom(index ohlcvIndex) []string {
	roots := slices.Clone(futuresSeries)
	watch := index["watchlist"]
	for _, row := range watch.Watchlist[:min(len(watch.Watchlist), maxOwnerWatchlist)] {
		root := row[1] + ":" + row[0]
		if watchlistFuture(row) && slices.Contains(watch.VerifiedRoots, root) && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	ids := []string{}
	for _, root := range roots {
		for _, tf := range storedTimeframes {
			ids = append(ids, root+":"+tf)
		}
	}
	ids = ids[:min(len(ids), maxScheduledSeries)]
	for _, root := range tileSeriesRoots {
		for _, tf := range tileTimeframes {
			if id := root + ":" + tf; !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (s *Service) seriesIDs(ctx context.Context, _ ...bool) []string {
	return seriesIDsFrom(s.seriesIndex(ctx))
}
func (s *Service) scheduledSeries(ctx context.Context, id string) bool {
	return slices.Contains(s.seriesIDs(ctx), id)
}
func (s *Service) canUseSeries(ctx context.Context, id string) bool {
	return defaultSeries(id) || tileSeries(id) || (s.owner(core.UserFrom(ctx)) && s.scheduledSeries(ctx, id))
}

func globexOpen(now time.Time) bool {
	if marketLocation == nil {
		return false
	}
	local := now.In(marketLocation)
	// shortcut: holidays cost a few empty refreshes; add a CME holiday table if logs warrant it.
	switch local.Weekday() {
	case time.Saturday:
		return false
	case time.Sunday:
		return local.Hour() >= 18
	case time.Friday:
		return local.Hour() < 17
	default:
		return local.Hour() != 17
	}
}

// globexClose is the 17:00 New York end of the CME trade date day, or false on a weekend or a holiday, which has no
// trade date. The NYSE holiday table stands in for CME's: the US holidays fall on the same days, and on a Good Friday
// CME trades some years (2026: equity index for a morning), so that day's bar ends at the next trade date, late, never
// early. Dates past the table run the plain weekday rule.
func globexClose(day time.Time) (time.Time, bool) {
	local := day.In(marketLocation)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || nyseClosed[local.Format("2006-01-02")] {
		return time.Time{}, false
	}
	return time.Date(local.Year(), local.Month(), local.Day(), 17, 0, 0, 0, marketLocation), true
}

// timeframeDuration is a minute or hour interval's length, else a day; 1w and 1M callers handle their own calendar.
func timeframeDuration(tf string) time.Duration {
	if span, err := time.ParseDuration(tf); err == nil {
		return span
	}
	return 24 * time.Hour
}
func seriesCadence(tf string, now time.Time) time.Duration {
	if !globexOpen(now) {
		return 12 * time.Hour
	}
	return min(time.Hour, timeframeDuration(tf))
}

// Tile series refresh every 12 hours whatever the session; other series follow seriesCadence.
func seriesCadenceFor(id string, now time.Time) time.Duration {
	if tileSeries(id) {
		return 12 * time.Hour
	}
	return seriesCadence(strings.Split(id, ":")[2], now)
}

func seriesHash(id string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return h.Sum32()
}

// Hourly and daily series keep a stable minute offset instead of arriving together at :00;
// tile series spread the same way across their 12-hour window.
func seriesSlot(id string, now time.Time) int64 {
	parts := strings.Split(id, ":")
	cadence := seriesCadenceFor(id, now)
	offset := time.Duration(0)
	if tileSeries(id) {
		offset = time.Duration(seriesHash(id)%720) * time.Minute
	} else if globexOpen(now) && (parts[2] == "1h" || parts[2] == "1d") {
		offset = time.Duration(seriesHash(id)%60) * time.Minute
	}
	return publicSlot(now.Add(-offset), cadence) + offset.Milliseconds()
}

func (s *Service) seriesDue(ctx context.Context, id string, entry seriesEntry) (bool, bool) {
	if tileSeries(id) {
		// shortcut: the index alone decides a tile (no 34 KB read per tile per minute), so a missing
		// tile key refills at its next 12 h slot (production Redis is noeviction); read the series here if keys go missing.
		missing := entry.At == "" || entry.N == 0
		if s.now().Before(parseISO(entry.RetryAt)) {
			return false, missing
		}
		return missing || seriesSlot(id, s.now()) > seriesSlot(id, parseISO(entry.At)), missing
	}
	series, exists := s.storedSeries(ctx, ohlcvPrefix+id)
	missing := !exists || len(series.T) == 0
	now := s.now()
	if now.Before(parseISO(entry.RetryAt)) {
		return false, missing
	}
	at := parseISO(entry.At)
	closedSinceRefresh := !globexOpen(now) && globexOpen(at)
	short := needsSeriesBackfill(series, now, strings.Split(id, ":")[2]) && (entry.FullAt == "" || now.Sub(parseISO(entry.FullAt)) >= 12*time.Hour)
	return missing || entry.At == "" || closedSinceRefresh || short || seriesSlot(id, now) > seriesSlot(id, at), missing
}

func needsSeriesBackfill(series ohlcvSeries, now time.Time, tf string) bool {
	return len(series.T) > 0 && len(series.T) < seriesKeep && time.Unix(series.T[0], 0).After(now.Add(-time.Duration(seriesKeep)*timeframeDuration(tf)))
}

func (s *Service) refreshSeries(ctx context.Context, id string, entry seriesEntry) (seriesEntry, error) {
	if ctx.Err() != nil {
		return entry, ctx.Err()
	}
	parts := strings.Split(id, ":")
	old, exists := s.storedSeries(ctx, ohlcvPrefix+id)
	count := seriesKeep
	full := !exists || len(old.T) == 0 || needsSeriesBackfill(old, s.now(), parts[2]) && (entry.FullAt == "" || s.now().Sub(parseISO(entry.FullAt)) >= 12*time.Hour)
	if !full {
		count = int(min(float64(seriesKeep), max(3, math.Ceil(s.now().Sub(time.Unix(old.T[len(old.T)-1], 0)).Seconds()/timeframeDuration(parts[2]).Seconds())+3)))
	}
	value, err := s.loadBars(context.WithValue(ctx, seriesRefreshKey{}, id), barInput{parts[1], parts[0], parts[2], count})
	if ctx.Err() != nil {
		return entry, ctx.Err()
	}
	if err == nil && tileSeries(id) {
		// A tile waits 12 h for its next refresh, so a forming bar would read as closed until then.
		// shortcut: the session's last 1h bar (15:30 ET) is dropped when fetched before 16:30 and lands on the next refresh.
		bars := slices.DeleteFunc(arr(value["bars"]), func(bar any) bool {
			return parseISO(obj(bar)["time"]).Add(timeframeDuration(parts[2])).After(s.now())
		})
		value["bars"] = bars
		if len(bars) == 0 && len(old.T) == 0 {
			err = errFeedEmpty
		}
	}
	if errors.Is(err, errOHLCVBudget) || errors.Is(err, core.ErrCacheBusy) || errors.Is(err, core.ErrSourceCooldown) {
		return entry, err
	}
	if err == nil {
		merged := mergeSeries(old, value, seriesKeep, s.now(), false)
		if err = s.store().SetShared(ctx, ohlcvPrefix+id, merged, ohlcvTTL); err != nil {
			return entry, err
		}
		fullAt := entry.FullAt
		if full {
			fullAt = iso(s.now())
		}
		return seriesEntry{At: merged.UpdatedAt, LastT: merged.T[len(merged.T)-1], N: len(merged.T), FullAt: fullAt}, nil
	}
	entry.Fails++
	entry.Negative = errors.Is(err, errNoBars)
	if tileSeries(id) && (entry.Negative || errors.Is(err, errFeedEmpty)) {
		entry.Empties++
	}
	// One failed fetch must not leave an hour-long hole: the first retry comes within five minutes.
	backoff := min(5*time.Minute, seriesCadenceFor(id, s.now()))
	for i := 1; i < entry.Fails && backoff < time.Hour; i++ {
		backoff = min(time.Hour, 2*backoff)
	}
	if entry.Negative {
		backoff = time.Hour
	}
	// A tile root with no data would otherwise cost about 75 calls a day; six failures in a row (rolled back
	// when a trip blames the session) or tileDeadEmpties empty answers (never rolled back) mean a daily retry.
	if tileSeries(id) && (entry.Fails >= 6 || entry.Empties >= tileDeadEmpties) {
		backoff = 24 * time.Hour
	}
	entry.RetryAt = iso(s.now().Add(backoff))
	slog.Warn("ohlcv_series_failed", "id", id, "fails", entry.Fails, "error", err)
	return entry, err
}

func seriesPriority(id string, entry seriesEntry, missing, emptyRoot bool) []string {
	negative := "0"
	// A tile root with an empty answer since a series' last success (emptyRoot) waits behind the other tiles,
	// which answer first and reset the streak.
	if entry.Negative || entry.At == "" && entry.Fails > 0 || emptyRoot {
		negative = "1"
	}
	// Default futures rank first even after a failure, so a cold one never waits behind the tile fill.
	first := "1"
	defaults := "1"
	if defaultSeries(id) {
		first, defaults = "0", "0"
	} else if tileSeries(id) {
		defaults = "2"
	}
	absent := "1"
	if missing {
		absent = "0"
	}
	tf := strings.Split(id, ":")[2]
	period := "3"
	if tf == "5m" {
		period = "0"
	} else if tf == "15m" {
		period = "1"
	} else if tf == "1h" {
		period = "2"
	}
	pending := entry.PendingAt
	if pending == "" {
		pending = "~"
	}
	return []string{first, negative, defaults, absent, period, pending, tf}
}

// only restricts a cold-miss kick to one series; normal passes scan the bounded universe.
func (s *Service) syncSeriesOHLCV(ctx context.Context, only ...string) {
	ctx, cancel := context.WithTimeout(ctx, seriesBudget)
	defer cancel()
	started := s.now()
	ctx = context.WithValue(ctx, ohlcvWindowKey{}, ohlcvWindow{started, seriesBudget})
	token, acquired, err := s.store().Acquire(ctx, seriesLock, 90*time.Second)
	if err != nil {
		s.seriesStopped("lock_error", "error", err)
		return
	} else if !acquired {
		s.seriesStopped("locked")
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), seriesLock, token)
	index := ohlcvIndex{}
	if _, err = s.store().Get(ctx, seriesIndexKey, &index); err != nil {
		s.seriesStopped("index_read", "error", err)
		return
	}
	defer func() { _ = s.store().SetShared(context.WithoutCancel(ctx), seriesIndexKey, index, ohlcvTTL) }()
	// A trip in another lane or an earlier pass is applied here, even while the pause holds.
	s.applyEmptyRollback(ctx, index)
	s.applyFeedRecovery(ctx, index)
	if len(only) == 0 {
		s.syncOHLCVWatchlist(ctx, index)
	}
	s.reportSeriesCap(index)
	if paused, err := s.store().Get(ctx, feedPausedKey, nil); err != nil {
		s.seriesStopped("pause_read", "error", err)
		return
	} else if paused {
		s.seriesStopped("feed_paused")
		return
	} else if s.sidecar("/history", nil) == "" {
		s.seriesStopped("no_sidecar")
		return
	}
	ids := seriesIDsFrom(index)
	for id := range index {
		if id != "watchlist" && id != "universe" && !strings.HasPrefix(id, "probe:") && !slices.Contains(ids, id) {
			delete(index, id)
		}
	}
	type dueSeries struct {
		id               string
		missing, emptied bool
	}
	emptied := map[string]bool{}
	for id, entry := range index {
		if entry.Empties > 0 {
			emptied[id[:strings.LastIndex(id, ":")]] = true
		}
	}
	due := []dueSeries{}
	for _, id := range ids {
		if len(only) > 0 && !slices.Contains(only, id) {
			continue
		}
		if ready, missing := s.seriesDue(ctx, id, index[id]); ready {
			due = append(due, dueSeries{id, missing, emptied[id[:strings.LastIndex(id, ":")]]})
		}
	}
	slices.SortStableFunc(due, func(a, b dueSeries) int {
		ap, bp := seriesPriority(a.id, index[a.id], a.missing, a.emptied), seriesPriority(b.id, index[b.id], b.missing, b.emptied)
		for i := range ap {
			if c := strings.Compare(ap[i], bp[i]); c != 0 {
				return c
			}
		}
		return 0
	})
	fetched, failed, processed, tileCalls := 0, 0, 0, 0
	// feedMax and feedSum time each refreshSeries call, gate wait included; stop is the reason the loop ended early.
	feedMax, feedSum, stop := time.Duration(0), time.Duration(0), "none"
	defer func() {
		if len(due) > 0 {
			slog.Info("ohlcv_series_pass", "due", len(due), "fetched", fetched, "failed", failed, "skipped_budget", len(due)-processed, "ms", s.now().Sub(started).Milliseconds(),
				"feed_max_ms", feedMax.Milliseconds(), "feed_sum_ms", feedSum.Milliseconds(), "stop", stop)
		}
		failing := []string{}
		for _, id := range tileSeriesIDs {
			if index[id].Fails > 0 {
				failing = append(failing, id)
			}
		}
		if len(failing) > 0 {
			slog.Warn("ohlcv_tile_series_failing", "count", len(failing), "ids", failing[:min(len(failing), 20)])
		}
	}()
	for _, item := range due {
		entry := index[item.id]
		if entry.PendingAt == "" {
			entry.PendingAt = iso(s.now())
		}
		index[item.id] = entry
	}
	probed := len(only) > 0
	for _, item := range due {
		// Owner root probes keep their place ahead of the tile fill.
		if !probed && tileSeries(item.id) {
			probed = true
			s.probeWatchlistRoots(ctx, index)
		}
		if tileSeries(item.id) {
			if tileCalls >= tileCallsPerPass {
				continue
			}
			tileCalls++
		}
		if !s.requestFits(ctx, 0, feedCallBudget) {
			stop = budgetStop(ctx)
			s.seriesStopped("")
			return
		}
		callStarted := s.now()
		entry, err := s.refreshSeries(ctx, item.id, index[item.id])
		took := s.now().Sub(callStarted)
		feedMax, feedSum = max(feedMax, took), feedSum+took
		if ctx.Err() != nil || errors.Is(err, errOHLCVBudget) || errors.Is(err, core.ErrCacheBusy) || errors.Is(err, core.ErrSourceCooldown) {
			// Budget exhaustion is reported by ohlcv_series_pass as skipped_budget and ends a stop.
			if errors.Is(err, errOHLCVBudget) {
				stop = "budget"
				s.seriesStopped("")
			} else {
				stop = seriesStopReason(ctx, err)
				s.applyEmptyRollback(ctx, index)
				s.seriesStopped(stop, "id", item.id, "error", err)
			}
			return
		}
		entry.PendingAt = ""
		index[item.id] = entry
		processed++
		if err != nil {
			failed++
		} else {
			fetched++
		}
		if processed%5 == 0 {
			if err := s.store().SetShared(ctx, seriesIndexKey, index, ohlcvTTL); err != nil {
				stop = "index_write"
				s.seriesStopped(stop, "error", err)
				return
			}
		}
		if paused, _ := s.store().Get(ctx, feedPausedKey, nil); paused {
			stop = "feed_paused"
			s.seriesStopped(stop)
			return
		}
	}
	s.seriesStopped("")
	if !probed {
		s.probeWatchlistRoots(ctx, index)
	}
}

// applyEmptyRollback undoes in the index what a tripped empty streak charged: one failure per charge,
// the negative flag and the retry time, so those series follow the pause instead of an hour or a day.
// Empties stays, and a tile at tileDeadEmpties keeps its daily retry.
// shortcut: Get then Delete drops a trip landing between them (its series keep one charge); use GETDEL if logs show it.
func (s *Service) applyEmptyRollback(ctx context.Context, index ohlcvIndex) {
	ctx = context.WithoutCancel(ctx)
	var rollback feedEmptyStreak
	if ok, _ := s.store().Get(ctx, feedRollbackKey, &rollback); !ok {
		return
	}
	_ = s.store().Delete(ctx, feedRollbackKey)
	for _, id := range rollback.Charged {
		if entry, ok := index[id]; ok {
			entry.Fails = max(0, entry.Fails-1)
			index[id] = entry
		}
	}
	for _, id := range slices.Concat(rollback.Charged, rollback.Negative) {
		if entry, ok := index[id]; ok {
			entry.Negative = false
			if entry.Empties < tileDeadEmpties {
				entry.RetryAt = ""
			}
			index[id] = entry
		}
	}
}

// applyFeedRecovery makes every scheduled series that an outage backed off due again once the feed has answered
// with bars after a pause, tiles on their daily retry included. A never-seen root (Negative) keeps its hour, and as in
// applyEmptyRollback a tile at tileDeadEmpties keeps its day: waking dead tiles would refill the empty streak, trip
// again and wake them again on every recovery.
func (s *Service) applyFeedRecovery(ctx context.Context, index ohlcvIndex) {
	ctx = context.WithoutCancel(ctx)
	if ok, _ := s.store().Get(ctx, feedRecoveredKey, nil); !ok {
		return
	}
	_ = s.store().Delete(ctx, feedRecoveredKey)
	for _, id := range seriesIDsFrom(index) {
		if entry, ok := index[id]; ok && !entry.Negative && entry.Empties < tileDeadEmpties {
			entry.RetryAt = ""
			index[id] = entry
		}
	}
}

// seriesStopped logs why a series pass stopped early only when the reason changes, so a
// condition that repeats every minute appears once; "" marks a pass that reached its budget or end.
func (s *Service) seriesStopped(reason string, args ...any) {
	s.seriesStopMu.Lock()
	changed := s.seriesStop != reason
	s.seriesStop = reason
	s.seriesStopMu.Unlock()
	if changed && reason != "" {
		slog.Warn("ohlcv_series_stopped", append([]any{"reason", reason}, args...)...)
	}
}

// budgetStop names a pass that requestFits refused: it also refuses a cancelled context, which is no budget stop.
func budgetStop(ctx context.Context) string {
	if ctx.Err() != nil {
		return "cancelled"
	}
	return "budget"
}

func seriesStopReason(ctx context.Context, err error) string {
	switch {
	case ctx.Err() != nil:
		return "cancelled"
	case errors.Is(err, core.ErrCacheBusy):
		return "feed_busy"
	default:
		return "feed_paused"
	}
}

func (s *Service) RunOHLCVSync(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		s.syncSeriesOHLCV(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
