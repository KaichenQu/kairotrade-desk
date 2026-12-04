package market

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"kairotrade/internal/core"
)

var (
	errListingUnknown = errors.New("listing exchange unknown")
	// Gate misses never reach upstream, so they set no cooldown on the code for other users.
	errListingBudget = fmt.Errorf("listing lookups over budget: %w", core.ErrLoadSkipped)
	errListingPaused = fmt.Errorf("listing lookups paused: %w", core.ErrLoadSkipped)
	errListingBusy   = fmt.Errorf("listing lookups busy: %w", core.ErrLoadSkipped)
)

// Upstream lookups per window, per user and overall: a trickle beside the scheduler's quote pass, so a signed-in
// user typing codes cannot crowd the shared Yahoo allowance.
var listingBudget = struct {
	window    time.Duration
	user, all int
}{10 * time.Minute, 20, 60}

// listingPause holds every upstream lookup after a 429, or after listingFailLimit other failures (timeout, 5xx) in a
// row; a single failure cools only its own code. It is this route's own pause: a listing failure never calls
// stopYahoo or touches the scheduler's circuit.
const (
	listingPause     = 15 * time.Minute
	listingFailLimit = 3
	// At most listingInFlight lookups reach Yahoo at once; a request that waits listingSlotWait for a slot gives up.
	listingInFlight = 2
	listingSlotWait = time.Second
)

// listing answers a bare US code's listing exchange (NYSE, NASDAQ, AMEX) so the desk's one code field can open
// intraday periods without EXCHANGE:CODE typed in full. Signed-in only: core.Handler keeps the path private, and a
// guest's desk is daily-only anyway.
func (s *Service) listing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	symbol, ok := query(r, "symbol", "")
	if !ok || !fallbackRE.MatchString(symbol) {
		errJSON(w, 400, core.RequestLanguage(r).Text("请输入有效代码。", "Enter a valid ticker."))
		return
	}
	ticker := YahooTicker("US", symbol)
	// The quote snapshot the scheduler keeps already names the exchange of every symbol it tracks.
	if exchange := str(s.publicSnapshot(r.Context(), kindQuote, ticker)["exchange"]); exchange != "" {
		core.JSON(w, 200, M{"symbol": symbol, "exchange": exchange})
		return
	}
	user := core.UserFrom(r.Context()).ID
	// Detached with its own deadline: a client that gives up at 3 s still lets the lookup finish and be cached.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	// A listing does not change intraday: fresh for a day, served stale for a week, and a miss is held back ten
	// minutes so an unknown code cannot keep reaching the quote source.
	opts := core.CacheOptions{TTL: 24 * time.Hour, StaleTTL: 7 * 24 * time.Hour, ErrorCooldown: 10 * time.Minute}
	result, e := core.Remember(ctx, s.app.Cache, "market:listing:v1:"+symbol, opts, func(ctx context.Context) (string, error) {
		return s.lookupListing(ctx, ticker, user)
	})
	// Unknown, unmapped, over budget, busy, paused or the feed stopped: the desk falls back to the US auto market.
	if e != nil {
		core.JSON(w, 404, M{"symbol": symbol, "exchange": nil})
		return
	}
	core.JSON(w, 200, M{"symbol": symbol, "exchange": result.Value})
}

func (s *Service) lookupListing(ctx context.Context, ticker, user string) (string, error) {
	wait := time.NewTimer(listingSlotWait)
	defer wait.Stop()
	select {
	case s.listingSlots <- struct{}{}:
		defer func() { <-s.listingSlots }()
	case <-wait.C:
		return "", errListingBusy
	}
	if s.listingPaused(ctx) {
		return "", errListingPaused
	}
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || stopped {
		return "", fmt.Errorf("%w: %w", core.ErrSourceCooldown, core.ErrLoadSkipped)
	}
	if !s.listingAllowance(ctx, user) {
		return "", errListingBudget
	}
	// No upstream policy: off the scheduler's circuit and per-host gate.
	meta, e := s.yahooChartMeta(ctx, ticker)
	var status upstreamStatus
	answered := errors.As(e, &status)
	switch {
	case errors.Is(e, errChartEmpty), answered && status.code == http.StatusNotFound:
		s.listingFails.Store(0)
		return "", errListingUnknown
	case answered && status.code == http.StatusTooManyRequests:
		s.pauseListing(ctx)
		return "", e
	case e != nil:
		if s.listingFails.Add(1) >= listingFailLimit {
			s.pauseListing(ctx)
		}
		return "", e
	}
	s.listingFails.Store(0)
	// The exchange is read on its own: a listed code with a missing or odd price still has a listing.
	if exchange := yahooExchanges[str(meta["exchangeName"])]; exchange != "" {
		return exchange, nil
	}
	return "", errListingUnknown
}

// pauseListing records the pause deadline in the process and in the shared cache; listingPaused honours the later,
// so the pause outlives a cache outage that drops or evicts the key.
func (s *Service) pauseListing(ctx context.Context) {
	until := s.now().Add(listingPause).UnixMilli()
	s.listingPausedUntil.Store(until)
	s.listingFails.Store(0)
	_ = s.app.Cache.Set(ctx, "market:listing:v1:paused", until, listingPause)
}

func (s *Service) listingPaused(ctx context.Context) bool {
	until := s.listingPausedUntil.Load()
	var shared int64
	if ok, _ := s.app.Cache.Get(ctx, "market:listing:v1:paused", &shared); ok && shared > until {
		until = shared
	}
	return s.now().UnixMilli() < until
}

// listingAllowance spends one upstream lookup from the user's and the overall budget of the current window. The
// check and the spend run under one lock, so the count is exact on one API instance.
// shortcut: several API instances would share the cache counters get-then-set and could overshoot; an atomic INCR
// on the Cache closes that if the API ever runs more than one instance.
func (s *Service) listingAllowance(ctx context.Context, user string) bool {
	s.listingMu.Lock()
	defer s.listingMu.Unlock()
	window := s.now().Truncate(listingBudget.window).Unix()
	budgets := []struct {
		key   string
		limit int
	}{
		{fmt.Sprintf("market:listing:v1:budget:%d:all", window), listingBudget.all},
		{fmt.Sprintf("market:listing:v1:budget:%d:user:%s", window, user), listingBudget.user},
	}
	counts := make([]int, len(budgets))
	for i, budget := range budgets {
		_, _ = s.app.Cache.Get(ctx, budget.key, &counts[i])
		if counts[i] >= budget.limit {
			return false
		}
	}
	for i, budget := range budgets {
		_ = s.app.Cache.Set(ctx, budget.key, counts[i]+1, listingBudget.window)
	}
	return true
}
