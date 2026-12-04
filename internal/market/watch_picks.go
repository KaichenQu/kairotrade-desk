package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

// Daily watch picks (#300): fixed rules over the stored daily bars and Finnhub fundamentals, no model call.
// docs/REFERENCE.md lists the rules; supabase/migrations/026_watch_picks.sql holds the table.
const (
	watchPicksListKey      = "public:watch-picks:list:v1"
	watchPicksLeaseKey     = "public:watch-picks:execution:v1"
	watchPicksRetryKey     = "public:watch-picks:store-retry:v1"
	watchPicksDoneKey      = "public:watch-picks:done:v1:"    // + session date
	watchPicksAttemptKey   = "public:watch-picks:attempt:v1:" // + session date
	watchPickSessions      = 10
	watchPickMax           = 2
	watchPickFundamentals  = 10
	watchPickAttempts      = 3
	watchPickRetryDelay    = 15 * time.Minute
	watchPickStoreBackoff  = 10 * time.Minute
	watchPickTimeout       = 3 * time.Minute
	watchPickMarkerTTL     = 4 * 24 * time.Hour
	watchPickListTTL       = 30 * 24 * time.Hour
	watchPickWindow        = 30 // aligned closes: 20 returns for the down-day rule, 10 days × 20-day lows
	watchPickMinBars       = 200
	watchPickMetricPath    = "/stock/metric"
	watchPickBenchmark     = "SPY"
	watchPickDownDaysFloor = 5
)

var (
	errWatchPicksDenied   = errors.New("watch picks fundamentals denied")
	errWatchPicksBars     = errors.New("benchmark series not current")
	errWatchPicksTable    = errors.New("watch picks table request failed")
	errWatchPicksCalendar = errors.New("session calendar unavailable")
	errWatchPicksCache    = errors.New("watch picks cache write failed")
)

// watchPickRunClass names the cause of a failed run for watch_picks_failed; FailureLog never prints the error text.
func watchPickRunClass(err error) string {
	for _, c := range []struct {
		err   error
		class string
	}{{errWatchPicksTable, "table"}, {errWatchPicksCalendar, "calendar"}, {errWatchPicksCache, "cache"}, {errFinnhubUnavailable, "finnhub"}, {errWatchPicksBars, "bars"}} {
		if errors.Is(err, c.err) {
			return c.class
		}
	}
	return ""
}

// The watch_picks_built counts: every pool symbol lands in one pool reason, every checked candidate in one fundamentals reason.
var (
	watchPickPoolReasons        = []string{"not_stock", "recent", "no_series", "short_or_stale", "failed_uptrend", "failed_down_days", "failed_low", "technical"}
	watchPickFundamentalReasons = []string{"metric_missing", "metric_not_positive", "ratings_unusable", "ratings_not_buy", "picks"}
)

type WatchPick struct {
	Symbol string  `json:"symbol"`
	Date   string  `json:"date"`
	Close  float64 `json:"close"`
}

type watchPickRow struct {
	Date  string `json:"pick_date"`
	Picks []struct {
		Symbol string  `json:"symbol"`
		Close  float64 `json:"close"`
	} `json:"picks"`
}

type watchPickAttempt struct {
	Count  int       `json:"count"`
	NextAt time.Time `json:"nextAt"`
}

// watchPickSessionDates lists the NYSE sessions before date, newest first.
func watchPickSessionDates(date string, count int) []string {
	day, err := time.ParseInLocation("2006-01-02", date, marketLocation)
	if err != nil {
		return nil
	}
	dates := []string{}
	for back := 1; len(dates) < count && back <= count*3+10; back++ {
		previous := day.AddDate(0, 0, -back)
		if nyseCloseMinute(previous) != 0 {
			dates = append(dates, previous.Format("2006-01-02"))
		}
	}
	return dates
}

// watchPickWindowStart is the oldest of the watchPickSessions sessions ending on date.
func watchPickWindowStart(date string) string {
	dates := watchPickSessionDates(date, watchPickSessions-1)
	if len(dates) == 0 {
		return date
	}
	return dates[len(dates)-1]
}

type watchPickChecks struct {
	Uptrend, Resilient, HeldLow bool
	Edge                        float64
}

func (c watchPickChecks) passed() bool { return c.Uptrend && c.Resilient && c.HeldLow }

func watchPickCloses(series ohlcvSeries) map[string]float64 {
	closes := map[string]float64{}
	for i, at := range series.T {
		closes[rowDate(time.Unix(at, 0))] = series.C[i]
	}
	return closes
}

func movingAverage(closes []float64, end, length int) float64 {
	total := 0.0
	for _, value := range closes[end-length+1 : end+1] {
		total += value
	}
	return total / float64(length)
}

// closingLow: the close at t is below each of the 19 closes before it.
func closingLow(closes []float64, t int) bool {
	return closes[t] < slices.Min(closes[t-19:t])
}

// watchPickTechnical applies the three daily-bar rules; ok is false when either series is too short or not current.
func watchPickTechnical(stock, spy ohlcvSeries, date string) (checks watchPickChecks, ok bool) {
	last := len(stock.T) - 1
	if last+1 < watchPickMinBars || len(spy.T) < watchPickWindow || rowDate(time.Unix(stock.T[last], 0)) != date || rowDate(time.Unix(spy.T[len(spy.T)-1], 0)) != date {
		return checks, false
	}
	c := stock.C
	sma50, sma200 := movingAverage(c, last, 50), movingAverage(c, last, 200)
	checks.Uptrend = c[last] > sma50 && sma50 > sma200 && sma50 > movingAverage(c, last-20, 50)
	// Down days and lows are read on SPY's sessions; a stock missing one of them does not qualify.
	byDate := watchPickCloses(stock)
	market, aligned := spy.C[len(spy.C)-watchPickWindow:], make([]float64, watchPickWindow)
	for i, at := range spy.T[len(spy.T)-watchPickWindow:] {
		value, present := byDate[rowDate(time.Unix(at, 0))]
		if !present {
			return checks, false
		}
		aligned[i] = value
	}
	down, marketMove, stockMove := 0, 1.0, 1.0
	for t := watchPickWindow - 20; t < watchPickWindow; t++ {
		if market[t] < market[t-1] {
			down++
			marketMove *= market[t] / market[t-1]
			stockMove *= aligned[t] / aligned[t-1]
		}
	}
	checks.Edge = stockMove - marketMove
	checks.Resilient = down >= watchPickDownDaysFloor && checks.Edge > 0
	marketLow, stockLow := false, false
	for t := watchPickWindow - 10; t < watchPickWindow; t++ {
		marketLow = marketLow || closingLow(market, t)
		stockLow = stockLow || closingLow(aligned, t)
	}
	checks.HeldLow = !(marketLow && stockLow)
	return checks, true
}

type watchPickCandidate struct {
	symbol string
	close  float64
	checks watchPickChecks
}

// watchPickPool is the fixed public lists only. The owner watchlist and per-user bar ids have stored daily bars too, but a
// pick is public and owner-only data stays behind the owner check (AGENTS.md); a symbol on both stays eligible.
func watchPickPool() []string {
	pool := slices.Concat(homeDailyUniverse(), dailyUniverse, leaderTickers(), hotUniverse)
	slices.Sort(pool)
	return slices.Compact(pool)
}

func finnhubTicker(ticker string) string { return strings.ReplaceAll(ticker, "-", ".") }

// watchPickFinnhubError reads the cooldown a failed basic-financials call left on its own scope: a 403 means this
// credential's plan lacks them. Every other failure, a 401 for a bad key included, is retried as usual.
func (s *Service) watchPickFinnhubError(ctx context.Context, err error) error {
	var marker M
	if _, e := s.store().Get(ctx, s.finnhubKey("cooldown:"+watchPickMetricPath), &marker); e == nil && parseISO(marker["until"]).After(s.now()) && n(marker["status"]) == http.StatusForbidden {
		return errWatchPicksDenied
	}
	return err
}

// watchPickFundamentals: TTM EPS above zero, TTM revenue growth above zero, and more buy than sell ratings in the latest month.
// It returns the watch_picks_built reason, "picks" for a candidate that passes.
func (s *Service) watchPickFundamentals(ctx context.Context, ticker, date string) (string, error) {
	symbol := finnhubTicker(ticker)
	var metric struct {
		Metric struct {
			EPS           *float64 `json:"epsTTM"`
			RevenueGrowth *float64 `json:"revenueGrowthTTMYoy"`
		} `json:"metric"`
	}
	if err := s.finnhubJSON(ctx, watchPickMetricPath, url.Values{"symbol": {symbol}, "metric": {"all"}}, &metric); err != nil {
		return "", s.watchPickFinnhubError(ctx, err)
	}
	if metric.Metric.EPS == nil || metric.Metric.RevenueGrowth == nil {
		return "metric_missing", nil
	}
	if *metric.Metric.EPS <= 0 || *metric.Metric.RevenueGrowth <= 0 {
		return "metric_not_positive", nil
	}
	ratings, err := s.fetchAnalyst(ctx, symbol)
	if errors.Is(err, errFinnhubUnavailable) {
		return "", err
	}
	if err != nil { // a response without usable rows is missing data
		return "ratings_unusable", nil
	}
	latest := obj(ratings["latest"])
	day, _ := time.Parse("2006-01-02", date)
	recent := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0).Format("2006-01-02")
	if latest == nil || str(latest["period"]) < recent {
		return "ratings_unusable", nil
	}
	if n(latest["buy"])+n(latest["strongBuy"]) <= n(latest["sell"])+n(latest["strongSell"]) {
		return "ratings_not_buy", nil
	}
	return "picks", nil
}

// buildWatchPicks selects at most watchPickMax picks for the session; recent holds symbols picked in the sessions before it.
func (s *Service) buildWatchPicks(ctx context.Context, date string, recent map[string]bool) ([]WatchPick, error) {
	spy, ok := s.dailySeries(ctx, watchPickBenchmark)
	if !ok || len(spy.T) == 0 || rowDate(time.Unix(spy.T[len(spy.T)-1], 0)) != date {
		return nil, errWatchPicksBars
	}
	stocks, err := USStockTypes(ctx, s.app, s.finnhubJSON)
	if err != nil && !errors.Is(err, errFinnhubUnavailable) {
		return nil, fmt.Errorf("%w: %w", errWatchPicksCache, err) // its only other errors are cache reads and writes
	}
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	candidates := []watchPickCandidate{}
	pool := watchPickPool()
	for _, ticker := range pool {
		series, ok := ohlcvSeries{}, false
		checks := watchPickChecks{}
		switch {
		case stocks[finnhubTicker(ticker)] == "":
			counts["not_stock"]++
		case recent[ticker]:
			counts["recent"]++
		default:
			if series, ok = s.dailySeries(ctx, ticker); !ok {
				counts["no_series"]++
			} else if checks, ok = watchPickTechnical(series, spy, date); !ok {
				counts["short_or_stale"]++
			} else if !checks.Uptrend {
				counts["failed_uptrend"]++
			} else if !checks.Resilient {
				counts["failed_down_days"]++
			} else if !checks.HeldLow {
				counts["failed_low"]++
			} else {
				counts["technical"]++
				candidates = append(candidates, watchPickCandidate{ticker, series.C[len(series.C)-1], checks})
			}
		}
	}
	slices.SortFunc(candidates, func(a, b watchPickCandidate) int {
		if a.checks.Edge != b.checks.Edge {
			if a.checks.Edge > b.checks.Edge {
				return -1
			}
			return 1
		}
		return strings.Compare(a.symbol, b.symbol)
	})
	picks := []WatchPick{}
	checked := 0
	for _, candidate := range candidates[:min(len(candidates), watchPickFundamentals)] {
		reason, err := s.watchPickFundamentals(ctx, candidate.symbol, date)
		if err != nil {
			return nil, err
		}
		checked++
		counts[reason]++
		if reason == "picks" {
			picks = append(picks, WatchPick{candidate.symbol, date, candidate.close})
			if len(picks) == watchPickMax {
				break
			}
		}
	}
	fields := []any{"date", date, "pool", len(pool)}
	for _, reason := range watchPickPoolReasons {
		fields = append(fields, reason, counts[reason])
	}
	fields = append(fields, "checked", checked)
	for _, reason := range watchPickFundamentalReasons {
		fields = append(fields, reason, counts[reason])
	}
	slog.Info("watch_picks_built", fields...)
	return picks, nil
}

func (s *Service) watchPicksConfigured() bool {
	return s.app.Cache != nil && s.app.Get("SUPABASE_URL", "") != "" && s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != "" && s.app.Get("FINNHUB_API_KEY", "") != ""
}

// The table is written and read with the service role only (026_watch_picks.sql).
func (s *Service) watchPicksRequest(ctx context.Context, method, path string, extra map[string]string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	key := s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "")
	headers := map[string]string{"apikey": key, "Authorization": "Bearer " + key}
	for name, value := range extra {
		headers[name] = value
	}
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	status, err := core.FetchJSON(ctx, &client, method, strings.TrimRight(s.app.Get("SUPABASE_URL", ""), "/")+"/rest/v1/"+path, headers, body, out)
	if err != nil {
		s.failures.Log(s.app, "watch_picks_store_failed", s.now(), method+" watch_picks", status, "", err)
		return fmt.Errorf("%w: %w", errWatchPicksTable, err)
	}
	return nil
}

func (s *Service) watchPickRows(ctx context.Context, from, before string) ([]watchPickRow, error) {
	q := url.Values{"select": {"pick_date,picks"}, "order": {"pick_date.desc"}, "pick_date": {"gte." + from}}
	if before != "" {
		q.Add("pick_date", "lt."+before)
	}
	rows := []watchPickRow{}
	return rows, s.watchPicksRequest(ctx, "GET", "watch_picks?"+q.Encode(), nil, nil, &rows)
}

func (s *Service) hasWatchPickDay(ctx context.Context, date string) (bool, error) {
	rows := []watchPickRow{}
	err := s.watchPicksRequest(ctx, "GET", "watch_picks?"+url.Values{"select": {"pick_date"}, "pick_date": {"eq." + date}}.Encode(), nil, nil, &rows)
	return len(rows) > 0, err
}

// saveWatchPicks writes one row per session; a second write for the same session is ignored.
func (s *Service) saveWatchPicks(ctx context.Context, date string, picks []WatchPick) error {
	values := []M{}
	for _, pick := range picks {
		values = append(values, M{"symbol": pick.Symbol, "close": pick.Close})
	}
	return s.watchPicksRequest(ctx, "POST", "watch_picks?on_conflict=pick_date", map[string]string{"Prefer": "resolution=ignore-duplicates,return=minimal"}, M{"pick_date": date, "picks": values}, nil)
}

// publishWatchPicks copies the stored picks of the window ending on date into the cache the public route reads.
func (s *Service) publishWatchPicks(ctx context.Context, date string) error {
	rows, err := s.watchPickRows(ctx, watchPickWindowStart(date), "")
	if err != nil {
		return err
	}
	picks := []WatchPick{}
	for _, row := range rows {
		for _, pick := range row.Picks {
			picks = append(picks, WatchPick{pick.Symbol, row.Date, pick.Close})
		}
	}
	if err := s.store().SetShared(ctx, watchPicksListKey, picks, watchPickListTTL); err != nil {
		return fmt.Errorf("%w: %w", errWatchPicksCache, err)
	}
	return nil
}

// currentWatchPicks reads the cached list, keeping the picks of the last watchPickSessions sessions, newest first.
// Before the worker has published a list (026 not applied, first session not run) there are no picks.
func (s *Service) currentWatchPicks(ctx context.Context) ([]WatchPick, error) {
	var picks []WatchPick
	hit, err := s.store().Get(ctx, watchPicksListKey, &picks)
	at := expectedDailyPass(s.now())
	if err != nil || !hit || at.IsZero() {
		return []WatchPick{}, err
	}
	from := watchPickWindowStart(at.Format("2006-01-02"))
	current := []WatchPick{}
	for _, pick := range picks {
		if pick.Date >= from && symbolRE.MatchString(pick.Symbol) && pick.Close > 0 {
			current = append(current, pick)
		}
	}
	slices.SortStableFunc(current, func(a, b WatchPick) int { return strings.Compare(b.Date, a.Date) })
	return current, nil
}

// watchPickSymbols joins the quote, spark and daily-bar id lists, so a signed-out visitor sees each listed pick.
func (s *Service) watchPickSymbols(ctx context.Context) []string {
	picks, _ := s.currentWatchPicks(ctx)
	symbols := []string{}
	for _, pick := range picks {
		if !slices.Contains(symbols, pick.Symbol) {
			symbols = append(symbols, pick.Symbol)
		}
	}
	return symbols
}

func (s *Service) watchPicks(w http.ResponseWriter, r *http.Request) {
	picks, err := s.currentWatchPicks(r.Context())
	if err != nil {
		disableSnapshotCache(w)
		core.JSON(w, 503, M{"code": "WATCH_PICKS_UNAVAILABLE", "error": core.RequestLanguage(r).Text("观察仓暂不可用，请稍后再试。", "Watch picks are temporarily unavailable. Check back shortly."), "retryAfterSeconds": 60})
		return
	}
	// An empty list may come from a cache outage (a closed cache reads as a miss), so only a populated list is cacheable.
	if len(picks) == 0 {
		disableSnapshotCache(w)
	}
	core.JSON(w, 200, M{"picks": picks})
}

// RunWatchPicks follows the scan worker: a minute tick, a bounded attempt counter written before work, a shared lease,
// and the stored row as the durable done marker. A session runs once its daily bar pass has completed.
func (s *Service) RunWatchPicks(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.refreshWatchPicks(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) refreshWatchPicks(ctx context.Context) {
	if !s.watchPicksConfigured() {
		return
	}
	at := expectedDailyPass(s.now())
	if at.IsZero() {
		return
	}
	date := at.Format("2006-01-02")
	// A table that cannot be read (026 not applied, an outage) is retried every 10 minutes, not every tick.
	backoff := func() { _ = s.store().SetShared(ctx, watchPicksRetryKey, true, watchPickStoreBackoff) }
	if wait, err := s.store().Get(ctx, watchPicksRetryKey, nil); err != nil || wait {
		return
	}
	// Rebuild a lost list from the table.
	if hit, err := s.store().Get(ctx, watchPicksListKey, nil); err == nil && !hit && s.publishWatchPicks(ctx, date) != nil {
		backoff()
		return
	}
	doneKey := watchPicksDoneKey + date
	if hit, err := s.store().Get(ctx, doneKey, nil); err != nil || hit {
		return
	}
	var barsDone bool
	if _, err := s.store().Get(ctx, dailyDoneKey(date), &barsDone); err != nil || !barsDone {
		return
	}
	attemptKey := watchPicksAttemptKey + date
	if _, allowed, err := s.watchPickAttempt(ctx, attemptKey); err != nil || !allowed {
		return
	}
	if exists, err := s.hasWatchPickDay(ctx, date); err != nil || exists {
		if err != nil {
			backoff()
		} else if s.publishWatchPicks(ctx, date) == nil {
			_ = s.store().SetShared(ctx, doneKey, true, watchPickMarkerTTL)
		}
		return
	}
	token, acquired, err := s.store().Acquire(ctx, watchPicksLeaseKey, watchPickTimeout+time.Minute)
	if err != nil || !acquired {
		return
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = s.store().Release(release, watchPicksLeaseKey, token)
	}()
	// Recheck inside the lease: another instance may have finished the session meanwhile.
	if exists, err := s.hasWatchPickDay(ctx, date); err != nil || exists {
		return
	}
	attempt, allowed, err := s.watchPickAttempt(ctx, attemptKey)
	if err != nil || !allowed {
		return
	}
	attempt.Count++
	attempt.NextAt = s.now().Add(watchPickRetryDelay)
	// Persist before work: a crash still consumes its attempt.
	if s.store().SetShared(ctx, attemptKey, attempt, watchPickMarkerTTL) != nil {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, watchPickTimeout)
	defer cancel()
	if err := s.executeWatchPicks(runCtx, date); err != nil {
		// The next attempt waits from the failure, not from the start of a run that may have used its whole timeout.
		attempt.NextAt = s.now().Add(watchPickRetryDelay)
		record, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		_ = s.store().SetShared(record, attemptKey, attempt, watchPickMarkerTTL)
		stop()
		s.failures.Log(s.app, "watch_picks_failed", s.now(), "run", 0, watchPickRunClass(err), err)
		if attempt.Count >= watchPickAttempts {
			s.failures.Log(s.app, "watch_picks_abandoned", s.now(), "run", 0, "attempts", err)
		}
		return
	}
	_ = s.store().SetShared(ctx, doneKey, true, watchPickMarkerTTL)
}

func (s *Service) executeWatchPicks(ctx context.Context, date string) error {
	recent := map[string]bool{}
	before := watchPickSessionDates(date, watchPickSessions)
	if len(before) == 0 {
		return errWatchPicksCalendar
	}
	rows, err := s.watchPickRows(ctx, before[len(before)-1], date)
	if err != nil {
		return err
	}
	for _, row := range rows {
		for _, pick := range row.Picks {
			recent[pick.Symbol] = true
		}
	}
	picks, err := s.buildWatchPicks(ctx, date, recent)
	if errors.Is(err, errWatchPicksDenied) {
		// The credential cannot read this data, so the session keeps no picks instead of retrying.
		s.failures.Log(s.app, "watch_picks_fundamentals_denied", s.now(), "GET "+watchPickMetricPath, http.StatusForbidden, "denied", err)
		picks, err = []WatchPick{}, nil
	}
	if err != nil {
		return err
	}
	if err := s.saveWatchPicks(ctx, date, picks); err != nil {
		return err
	}
	return s.publishWatchPicks(ctx, date)
}

func (s *Service) watchPickAttempt(ctx context.Context, key string) (watchPickAttempt, bool, error) {
	var attempt watchPickAttempt
	_, err := s.store().Get(ctx, key, &attempt)
	return attempt, attempt.Count < watchPickAttempts && !s.now().Before(attempt.NextAt), err
}
