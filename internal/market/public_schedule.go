package market

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const publicSnapshotTTL = 72 * time.Hour

const publicRegistryTTL = 7 * 24 * time.Hour

const publicRetryDelay = 10 * time.Minute

var defaultPublicSymbols = []string{"NVDA", "SPY", "^VIX", "^VIX9D", "^VIX3M", "^VVIX"}

func publicSlot(t time.Time, cadence ...time.Duration) int64 {
	period := 12 * time.Hour
	if len(cadence) > 0 {
		period = cadence[0]
	}
	return t.UTC().Truncate(period).UnixMilli()
}

// missedWindow reports a snapshot stale only after a whole window is missed, not while the current window's
// refresh is still landing (the minute tick and per-id fetches write each slot minutes after it opens).
func missedWindow(slot any, now time.Time, cadence ...time.Duration) bool {
	period := 12 * time.Hour
	if len(cadence) > 0 {
		period = cadence[0]
	}
	return int64(n(slot)) < publicSlot(now, period)-period.Milliseconds()
}

func publicKey(kind, id string) string { return "public:scheduled:v1:" + kind + ":" + id }

func (s *Service) publicSnapshot(ctx context.Context, kind, id string) M {
	var saved M
	if ok, _ := s.store().Get(ctx, publicKey(kind, id), &saved); !ok {
		return nil
	}
	return saved
}

// Parallel requests of one page load contend for the same registry key, so a busy lock is waited for, within a bound.
const (
	registryLockAttempts = 20
	registryLockWait     = 25 * time.Millisecond
)

// A cache-only request registers the bounded public ids it needs for later windows, in one locked write.
// Anonymous requests still read snapshots but never grow the shared registry.
func (s *Service) registerPublic(ctx context.Context, kind string, ids []string, limit int) {
	if core.UserFrom(ctx).ID == "" || len(ids) == 0 {
		return
	}
	key := publicKey("registry", kind)
	memo := func(id string) string { return kind + "\x00" + id }
	var current []string
	read := false
	due := []string{}
	for _, id := range ids {
		if slices.Contains(due, id) {
			continue
		}
		// Within the memo hour a present id is not rewritten; after it, the next registration moves the id to the tail,
		// so ids in use stay ahead of untouched ones when the cap trims.
		if s.recentlyRegistered(memo(id)) {
			if !read {
				_, _ = s.store().Get(ctx, key, &current)
				read = true
			}
			// The bounded list may have trimmed the id since; only a present id skips the write.
			if slices.Contains(current, id) {
				continue
			}
		}
		due = append(due, id)
	}
	if len(due) == 0 {
		return
	}
	skipped := func(reason string) {
		level := slog.LevelWarn
		if ctx.Err() != nil {
			level, reason = slog.LevelDebug, "cancelled" // the client went away; the cache is fine
		}
		core.Logger(s.app).Log(context.WithoutCancel(ctx), level, "public_register_skipped", "kind", kind, "ids", len(due), "reason", reason)
	}
	var token string
	for attempt := 1; ; attempt++ {
		var acquired bool
		var err error
		token, acquired, err = s.store().Acquire(ctx, key, 2*time.Second)
		if err == nil && acquired {
			break
		}
		if err != nil {
			skipped("lock_error")
			return
		}
		if attempt == registryLockAttempts || sleepOHLCV(ctx, registryLockWait) != nil {
			skipped("lock_busy")
			return
		}
	}
	defer s.store().Release(context.WithoutCancel(ctx), key, token)
	var entries []string
	if _, err := s.store().Get(ctx, key, &entries); err != nil {
		// Writing now would replace the whole registry with only these ids.
		skipped("read_error")
		return
	}
	updated := slices.DeleteFunc(entries, func(entry string) bool { return slices.Contains(due, entry) })
	updated = append(updated, due...)
	if len(updated) > limit {
		updated = updated[len(updated)-limit:]
	}
	if s.store().SetShared(ctx, key, updated, publicRegistryTTL) == nil {
		for _, id := range due {
			if slices.Contains(updated, id) {
				s.rememberRegistered(memo(id))
			}
		}
	}
}

const registeredMemoTTL = time.Hour

// shortcut: process-local memo, correct while one API process serves; move it to Redis if the API scales out.
func (s *Service) recentlyRegistered(memo string) bool {
	s.registeredMu.Lock()
	defer s.registeredMu.Unlock()
	at, ok := s.registered[memo]
	return ok && s.now().Sub(at) < registeredMemoTTL
}

func (s *Service) rememberRegistered(memo string) {
	s.registeredMu.Lock()
	defer s.registeredMu.Unlock()
	now := s.now()
	if s.registered == nil {
		s.registered = map[string]time.Time{}
	}
	if len(s.registered) >= 1024 {
		for k, at := range s.registered {
			if now.Sub(at) >= registeredMemoTTL {
				delete(s.registered, k)
			}
		}
		if len(s.registered) >= 1024 {
			clear(s.registered) // forgetting only costs one redundant registration per id
		}
	}
	s.registered[memo] = now
}

func (s *Service) publicEntries(ctx context.Context, kind string, defaults []string) []string {
	var entries []string
	_, _ = s.store().Get(ctx, publicKey("registry", kind), &entries)
	seen := map[string]bool{}
	out := []string{}
	for _, entry := range append(defaults, entries...) {
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}
	return out
}

// Rotate bounded providers so one slow or incomplete symbol cannot starve the rest.
func (s *Service) boundedDueID(ctx context.Context, kind string, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	cursorKey := publicKey("cursor", kind)
	var last string
	_, _ = s.store().Get(ctx, cursorKey, &last)
	start := 0
	for i, id := range ids {
		if id == last {
			start = (i + 1) % len(ids)
			break
		}
	}
	chosen := ""
	for offset := range ids {
		id := ids[(start+offset)%len(ids)]
		var attempt M
		_, _ = s.store().Get(ctx, publicKey(kind, id)+":attempt", &attempt)
		if int64(n(attempt["slot"])) >= publicSlot(s.now()) {
			continue
		}
		if chosen == "" {
			chosen = id
		}
		if hit, _ := s.store().Get(ctx, publicKey(kind, id), nil); !hit {
			chosen = id
			break
		}
	}
	if chosen != "" && s.store().SetShared(ctx, cursorKey, chosen, publicRegistryTTL) == nil {
		return []string{chosen}
	}
	return nil
}

func (s *Service) form4IDs(ctx context.Context) []string {
	return s.boundedDueID(ctx, kindSECForm4, s.secFilingIDs(ctx))
}

func (s *Service) reservePublicItem(ctx context.Context, slot int64, p Provider, id string) (func(), bool) {
	key := publicKey(p.Kind(), id)
	var attempted M
	_, _ = s.store().Get(ctx, key+":attempt", &attempted)
	if int64(n(attempted["slot"])) >= slot {
		return nil, false
	}
	token, acquired, err := s.store().Acquire(ctx, key+":sync", 40*time.Second)
	if err != nil || !acquired {
		return nil, false
	}
	release := func() { s.store().Release(context.WithoutCancel(ctx), key+":sync", token) }
	_, _ = s.store().Get(ctx, key+":attempt", &attempted)
	if int64(n(attempted["slot"])) >= slot {
		release()
		return nil, false
	}
	// Reserve the window before contacting a provider so failures cannot fan out.
	if err := s.store().SetShared(ctx, key+":attempt", M{"slot": slot}, p.Retention()); err != nil {
		release()
		return nil, false
	}
	return release, true
}

func (s *Service) savePublicItem(ctx context.Context, slot int64, p Provider, id string, value M, err error) {
	key := publicKey(p.Kind(), id)
	if err != nil || value == nil {
		core.Logger(s.app).Warn("public_sync_failed", "kind", p.Kind(), "id", id, "slot", slot, "error_class", publicErrorClass(err))
		// Shorten the reservation so a transient failure retries within minutes, not next window.
		_ = s.store().SetShared(context.WithoutCancel(ctx), key+":attempt", M{"slot": slot}, publicRetryDelay)
		return
	}
	if value["fetchedAt"] == nil {
		value["fetchedAt"] = iso(s.now())
	}
	value["slot"] = slot
	if err := s.store().SetShared(ctx, key, value, p.Retention()); err != nil {
		slog.Warn("public_cache_failed", "kind", p.Kind(), "id", id)
	} else if p.Kind() == kindNews {
		s.newsFeed.notify(id, value)
	} else if p.Kind() == kindSECForm4 && value["partial"] == true {
		retry := publicRetryDelay
		if n(value["pendingFilings"]) > 0 {
			retry = time.Minute
		}
		_ = s.store().SetShared(ctx, key+":attempt", M{"slot": slot}, retry)
	}
}

func (s *Service) syncPublicItem(ctx context.Context, slot int64, p Provider, id string) bool {
	release, reserved := s.reservePublicItem(ctx, slot, p, id)
	if !reserved {
		return false
	}
	defer release()
	value, err := p.Fetch(ctx, id)
	s.savePublicItem(ctx, slot, p, id, value, err)
	return true
}

func (s *Service) syncPublicBatches(ctx context.Context, slot int64, p batchProvider, ids []string) {
	key := publicKey(p.Kind(), "intraday-batch")
	token, acquired, err := s.store().Acquire(ctx, key+":sync", 40*time.Second)
	if err != nil || !acquired {
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), key+":sync", token)
	var stopped M
	_, _ = s.store().Get(ctx, key+":stopped", &stopped)
	if int64(n(stopped["slot"])) >= slot {
		return
	}
	for start := 0; start < len(ids); start += 20 {
		if ctx.Err() != nil {
			return
		}
		due := []string{}
		releases := []func(){}
		for _, id := range ids[start:min(start+20, len(ids))] {
			if release, reserved := s.reservePublicItem(ctx, slot, p, id); reserved {
				due = append(due, id)
				releases = append(releases, release)
			}
		}
		if len(due) == 0 {
			continue
		}
		values, err := p.FetchBatch(ctx, due)
		limited := errors.Is(err, errSparkRateLimited) || errors.Is(err, core.ErrCircuitOpen)
		if limited {
			// The shared stop marker also suppresses later minute ticks and other instances in this slot.
			_ = s.store().SetShared(context.WithoutCancel(ctx), key+":stopped", M{"slot": slot}, p.Retention())
			core.Logger(s.app).Warn("yahoo_stopped", "lane", "spark", "error_class", publicErrorClass(err), "slot", slot)
		}
		for _, id := range due {
			s.savePublicItem(ctx, slot, p, id, values[id], err)
		}
		for _, release := range releases {
			release()
		}
		if limited {
			return
		}
	}
}

// RunPublicSync catches up each provider window after a restart.
// The minute tick collects a 150-second intraday slot on the next tick (up to 60 seconds later).
func (s *Service) RunPublicSync(ctx context.Context) {
	kickCtx, cancelKicks := context.WithCancel(ctx)
	kicksDone := make(chan struct{})
	go func() { defer close(kicksDone); core.RunWorker(kickCtx, s.app, "ohlcv_kicks", s.runKicks) }()
	defer func() { cancelKicks(); <-kicksDone }()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		s.refreshScheduledPublic(ctx)
		s.syncDailyOHLCV(ctx)
		s.prewarmLongDaily(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) refreshScheduledPublic(ctx context.Context) {
	now := s.now()
	providers := s.publicProviders()
	// News goes first so its 2-minute window never waits behind a slow pass of the 12-hour sources.
	sort.SliceStable(providers, func(i, j int) bool { return providers[i].Kind() == kindNews && providers[j].Kind() != kindNews })
	for _, p := range providers {
		slot := publicSlot(now, p.Cadence(now))
		if batch, ok := p.(batchProvider); ok {
			s.syncPublicBatches(ctx, slot, batch, p.IDs(ctx))
			continue
		}
		if p.Kind() == kindQuote || p.Kind() == kindSpark {
			s.syncYahooPass(ctx, slot, p)
			continue
		}
		// IDs are read only when the provider's turn comes: SEC filings ids need the tickers snapshot synced above.
		for _, id := range p.IDs(ctx) {
			if ctx.Err() != nil {
				return
			}
			s.syncPublicItem(ctx, slot, p, id)
		}
	}
}

var errSparkRateLimited = errors.New("spark rate limited")

func (s *Service) loadSpark(ctx context.Context, tickers []string, rangeName, interval string) (M, error) {
	return s.loadSparkWithClient(ctx, s.app.Client, tickers, rangeName, interval)
}

func (s *Service) loadSparkWithClient(ctx context.Context, client *http.Client, tickers []string, rangeName, interval string) (M, error) {
	if len(tickers) == 0 {
		return nil, errors.New("empty spark request")
	}
	sort.Strings(tickers)
	var data M
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	target := "https://query1.finance.yahoo.com/v8/finance/spark?symbols=" + url.QueryEscape(strings.Join(tickers, ",")) + "&range=" + url.QueryEscape(rangeName) + "&interval=" + url.QueryEscape(interval)
	status, err := core.FetchJSON(ctx, client, http.MethodGet, target, map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "application/json"}, nil, &data)
	if status == http.StatusTooManyRequests {
		return nil, errSparkRateLimited
	}
	if err != nil {
		return nil, err
	}
	valid := false
	for _, ticker := range tickers {
		v := obj(data[ticker])
		if arr(v["timestamp"]) != nil && arr(v["close"]) != nil {
			valid = true
		}
	}
	if !valid {
		return nil, errors.New("invalid spark response")
	}
	if interval == "5m" {
		for _, ticker := range tickers {
			series := obj(data[ticker])
			if series != nil {
				series["interval"] = interval
				previous := series["chartPreviousClose"]
				if previous == nil {
					previous = obj(series["meta"])["chartPreviousClose"]
				}
				if previous == nil {
					previous = obj(series["meta"])["previousClose"]
				}
				if previous == nil {
					previous = series["previousClose"]
				}
				if previous != nil {
					series["previousClose"] = previous
				} else {
					delete(series, "previousClose")
				}
				delete(series, "meta")
				data[ticker] = series
			}
		}
	}
	return data, nil
}
