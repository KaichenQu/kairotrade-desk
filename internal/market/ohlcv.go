package market

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const ohlcvTTL = 400 * 24 * time.Hour
const ohlcvBudget = 50 * time.Second
const ohlcvPrefix = "ohlcv:v1:"
const longDailyTTL = 7 * 24 * time.Hour

// A session row can land after the 20:30 pass, so a pass re-fetches whatever still lacks it, a bounded number of times.
const dailyRetryRounds = 3
const dailyRetryGap = time.Hour

var errOHLCVRateLimited = errors.New("daily OHLCV rate limited")
var errDailyUnknown = errors.New("daily OHLCV instrument not found")

type ohlcvSeries struct {
	T         []int64   `json:"t"`
	O         []float64 `json:"o"`
	H         []float64 `json:"h"`
	L         []float64 `json:"l"`
	C         []float64 `json:"c"`
	V         []float64 `json:"v"`
	UpdatedAt string    `json:"updatedAt"`
	Source    string    `json:"source"`
	AsOf      string    `json:"asOf"`
	// ReadAt is when the daily store last replaced its last bar's values; asOf is that bar's last trade, which can
	// print before the close. A series stored before this field has none.
	ReadAt string `json:"readAt,omitempty"`
}

// lastRead is when the daily store read its last bar's values: ReadAt, or for a series stored without it the rule
// that came before it, asOf when that is later than the last bar's open, else the write time.
func (series ohlcvSeries) lastRead() string {
	if series.ReadAt != "" {
		return series.ReadAt
	}
	if len(series.T) > 0 && parseISO(series.AsOf).After(time.Unix(series.T[len(series.T)-1], 0)) {
		return series.AsOf
	}
	return series.UpdatedAt
}

func seriesKey(exchange, symbol, tf string) string {
	return ohlcvPrefix + exchange + ":" + symbol + ":" + tf
}

func dailyKey(ticker string) string { return seriesKey("US", ticker, "1d") }

func (s *Service) dailySeries(ctx context.Context, ticker string) (ohlcvSeries, bool) {
	return s.storedSeries(ctx, dailyKey(ticker))
}

func (s *Service) storedSeries(ctx context.Context, key string) (ohlcvSeries, bool) {
	var series ohlcvSeries
	ok, err := s.store().Get(ctx, key, &series)
	n := len(series.T)
	return series, ok && err == nil && len(series.O) == n && len(series.H) == n && len(series.L) == n && len(series.C) == n && len(series.V) == n
}

func (series ohlcvSeries) bars(count int) M {
	bars := []any{}
	for i := max(0, len(series.T)-count); i < len(series.T); i++ {
		bars = append(bars, M{"time": iso(time.Unix(series.T[i], 0)), "open": series.O[i], "high": series.H[i], "low": series.L[i], "close": series.C[i], "volume": series.V[i]})
	}
	return M{"bars": bars, "source": series.Source, "delayed": true, "asOf": series.AsOf}
}

func mergeSeries(old ohlcvSeries, value M, keep int, now time.Time, byDate bool) ohlcvSeries {
	rowsByTime, fetched := map[int64]M{}, map[int64]bool{}
	for pass, rows := range [][]any{arr(old.bars(len(old.T))["bars"]), arr(value["bars"])} {
		for _, raw := range rows {
			bar := obj(raw)
			at := parseISO(bar["time"])
			if at.IsZero() || (byDate && at.Before(now.Add(-370*24*time.Hour))) {
				continue
			}
			valid := true
			for _, key := range []string{"open", "high", "low", "close", "volume"} {
				if _, ok := number(bar[key]); !ok {
					valid = false
					break
				}
			}
			if !valid || n(bar["volume"]) < 0 || n(bar["low"]) > math.Min(n(bar["open"]), n(bar["close"])) || n(bar["high"]) < math.Max(n(bar["open"]), n(bar["close"])) {
				continue
			}
			key := at.Unix()
			if byDate {
				key = at.UTC().Truncate(24 * time.Hour).Unix()
			}
			rowsByTime[key], fetched[key] = bar, pass == 1
		}
	}
	times := make([]int64, 0, len(rowsByTime))
	for at := range rowsByTime {
		times = append(times, at)
	}
	slices.Sort(times)
	if keep > 0 && len(times) > keep {
		times = times[len(times)-keep:]
	}
	merged := ohlcvSeries{T: []int64{}, O: []float64{}, H: []float64{}, L: []float64{}, C: []float64{}, V: []float64{}, UpdatedAt: iso(now), Source: str(value["source"]), AsOf: str(value["asOf"])}
	for _, at := range times {
		bar := rowsByTime[at]
		merged.T = append(merged.T, parseISO(bar["time"]).Unix())
		merged.O = append(merged.O, n(bar["open"]))
		merged.H = append(merged.H, n(bar["high"]))
		merged.L = append(merged.L, n(bar["low"]))
		merged.C = append(merged.C, n(bar["close"]))
		merged.V = append(merged.V, n(bar["volume"]))
	}
	if len(merged.T) > 0 {
		last := time.Unix(merged.T[len(merged.T)-1], 0)
		incoming := arr(value["bars"])
		switch {
		case !byDate:
			merged.AsOf = iso(last)
		case len(incoming) > 0 && parseISO(obj(incoming[len(incoming)-1])["time"]).Equal(last) && merged.AsOf != "":
			// The parser validated this asOf against this very bar, in the exchange's own zone.
		case rowDate(parseISO(old.AsOf)) == rowDate(last):
			// A fetch that no longer carries the stored bar keeps that bar's observed time.
			merged.AsOf = old.AsOf
		default:
			merged.AsOf = iso(last)
		}
		if byDate {
			// A last bar this write did not carry is the old series' last bar, read when that series last read it.
			merged.ReadAt = old.lastRead()
			if fetched[times[len(times)-1]] {
				merged.ReadAt = iso(now)
			}
		}
	}
	return merged
}

func (s *Service) saveDaily(ctx context.Context, ticker string, value M) error {
	old, _ := s.dailySeries(ctx, ticker)
	series := mergeSeries(old, value, 0, s.now(), true)
	return s.store().SetShared(ctx, dailyKey(ticker), series, ohlcvTTL)
}

func (s *Service) fetchDailyOHLCV(ctx context.Context, ticker, period string) (M, error) {
	value, _, err := s.fetchDailyRows(ctx, ticker, period)
	return value, err
}

// fetchDailyRows also reports the times of the rows the parser rejected.
func (s *Service) fetchDailyRows(ctx context.Context, ticker, period string) (M, []int64, error) {
	release, err := s.reserveDailyRequest(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	var data M
	err = s.getJSON(ctx, "https://query1.finance.yahoo.com/v8/finance/chart/"+url.PathEscape(YahooTicker("US", ticker))+"?range="+period+"&interval=1d", 8*time.Second, &data, core.UpstreamCall{SkipRateLimitRetry: true})
	if errors.Is(err, errOHLCVRateLimited) || errors.Is(err, core.ErrCircuitOpen) {
		s.stopYahoo(ctx, "daily", err)
	}
	if err != nil {
		return nil, nil, err
	}
	return parseDailyRows(data, 10000, true)
}

func (s *Service) dailyTickers(ctx context.Context) []string {
	seen := map[string]bool{}
	tickers := []string{}
	add := func(ticker string) {
		if !seen[ticker] {
			seen[ticker] = true
			tickers = append(tickers, ticker)
		}
	}
	for _, ticker := range homeDailyUniverse() {
		add(ticker)
	}
	for _, ticker := range dailyUniverse {
		add(ticker)
	}
	for _, ticker := range leaderTickers() {
		add(ticker)
	}
	for _, ticker := range hotUniverse {
		add(ticker)
	}
	// Listed picks keep their daily bars, and so their month spark, even if the list that brought them in drops them.
	for _, ticker := range s.watchPickSymbols(ctx) {
		add(ticker)
	}
	for _, row := range s.ownerOHLCVWatchlist(ctx) {
		if watchlistDaily(row) {
			add(row[0])
		}
	}
	for _, id := range s.publicEntries(ctx, kindBars, nil) {
		parts := strings.Split(id, ":")
		if len(parts) == 3 && parts[0] == "US" && parts[2] == "1d" && fallbackRE.MatchString(parts[1]) {
			add(parts[1])
		}
	}
	if len(tickers) > maxDailyTickers {
		slog.Warn("ohlcv_universe_capped", "kind", "daily", "count", len(tickers))
		tickers = tickers[:maxDailyTickers]
	}
	return tickers
}

// expectedDailyPass also catches up the last completed NYSE session after a restart.
func expectedDailyPass(now time.Time) time.Time {
	if marketLocation == nil {
		return time.Time{}
	}
	local := now.In(marketLocation)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, marketLocation)
	for {
		if nyseCloseMinute(day) != 0 {
			// Keep the daily cutoff after the evening quote pass on every NYSE session, including early closes.
			at := day.Add(20*time.Hour + 30*time.Minute)
			if !local.Before(at) {
				return at
			}
		}
		day = day.AddDate(0, 0, -1)
	}
}

func dailyStale(now time.Time, asOf string) bool {
	at := parseISO(asOf)
	expected := expectedDailyPass(now)
	// regularMarketTime precedes the 20:30 ET daily pass cutoff on every session.
	// Freshness compares the session date, not the refresh hour.
	return at.IsZero() || expected.IsZero() || at.In(marketLocation).Format("2006-01-02") < expected.Format("2006-01-02")
}

func sleepOHLCV(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type dailyCursor struct {
	Date    string   `json:"date"`
	Index   int      `json:"index"`
	Tickers []string `json:"tickers"`
	Failed  []string `json:"failed"`
	// Round counts retries, and Tickers narrows to the missing names for each. RetryAt is set once a round has finished.
	Round        int            `json:"round,omitempty"`
	RetryAt      string         `json:"retryAt,omitempty"`
	FirstMissing int            `json:"firstMissing,omitempty"`
	Dropped      map[string]int `json:"dropped,omitempty"`
	Rejected     []string       `json:"rejected,omitempty"`
}

func dailyDoneKey(date string) string { return ohlcvPrefix + "daily:complete:" + date }

// rowDate is a daily row's date as the store keys it. Yahoo stamps a row inside its exchange's day in UTC too,
// while ET would move a 09:30 Hong Kong open onto the previous date.
func rowDate(at time.Time) string { return at.UTC().Format("2006-01-02") }

// noteDropped tallies rejected rows; Rejected names the tickers whose row for the pass's own session was among them.
func (pass *dailyCursor) noteDropped(ticker string, rows []int64) {
	for _, at := range rows {
		if pass.Dropped == nil {
			pass.Dropped = map[string]int{}
		}
		pass.Dropped[ticker]++
		if rowDate(time.Unix(at, 0)) == pass.Date && !slices.Contains(pass.Rejected, ticker) {
			pass.Rejected = append(pass.Rejected, ticker)
		}
	}
}

// dailyMissing lists the tickers whose last stored bar precedes the session. An unreadable series counts as missing, so
// one bad key costs bounded retries and cannot hold the pass open.
func (s *Service) dailyMissing(ctx context.Context, tickers []string, date string) []string {
	missing := []string{}
	unreadable := 0
	for _, ticker := range tickers {
		var series ohlcvSeries
		if _, err := s.store().Get(ctx, dailyKey(ticker), &series); err != nil {
			unreadable++
			missing = append(missing, ticker)
		} else if len(series.T) == 0 || rowDate(time.Unix(series.T[len(series.T)-1], 0)) < date {
			missing = append(missing, ticker)
		}
	}
	if unreadable > 0 {
		slog.Warn("ohlcv_daily_series_unreadable", "date", date, "count", unreadable)
	}
	return missing
}

// settleDailyPass decides what follows a finished round: wait, complete the pass, or start a retry, which it reports with true.
func (s *Service) settleDailyPass(ctx context.Context, cursorKey string, pass *dailyCursor, slot string, status M) bool {
	// The next slot's five-day fetch covers this session, so its retries have nothing left to add.
	superseded := pass.Date < slot
	if pass.RetryAt != "" && !superseded && s.now().Before(parseISO(pass.RetryAt)) {
		return false
	}
	missing := s.dailyMissing(ctx, pass.Tickers, pass.Date)
	if pass.FirstMissing == 0 {
		pass.FirstMissing = len(missing)
	}
	if len(missing) == 0 || pass.Round >= dailyRetryRounds || superseded {
		status["dailyAt"], status["dailyFailed"] = iso(s.now()), pass.Failed
		if s.store().SetShared(ctx, ohlcvPrefix+"status", status, ohlcvTTL) != nil || s.store().SetShared(ctx, dailyDoneKey(pass.Date), true, ohlcvTTL) != nil {
			return false
		}
		rows := 0
		for _, count := range pass.Dropped {
			rows += count
		}
		slog.Info("ohlcv_daily_pass", "date", pass.Date, "retries", pass.Round, "first_missing", pass.FirstMissing, "missing", len(missing), "failed", len(pass.Failed), "rows_dropped", rows, "tickers_dropped", len(pass.Dropped), "session_rejected", len(pass.Rejected))
		if len(missing) > 0 {
			slog.Warn("ohlcv_daily_session_missing", "date", pass.Date, "count", len(missing))
		}
		return false
	}
	if pass.RetryAt == "" {
		pass.RetryAt = iso(s.now().Add(dailyRetryGap))
		_ = s.store().SetShared(ctx, cursorKey, *pass, ohlcvTTL)
		return false
	}
	pass.Round++
	pass.Tickers, pass.Index, pass.Failed, pass.RetryAt = missing, 0, []string{}, ""
	return s.store().SetShared(ctx, cursorKey, *pass, ohlcvTTL) == nil
}

// dailyFirstRoundDone reports whether the slot's first round has finished, retries pending or not.
func (s *Service) dailyFirstRoundDone(ctx context.Context, date string) (bool, error) {
	var done bool
	if _, err := s.store().Get(ctx, dailyDoneKey(date), &done); err != nil || done {
		return done, err
	}
	var pass dailyCursor
	_, err := s.store().Get(ctx, ohlcvPrefix+"daily:cursor", &pass)
	return pass.Date == date && (pass.Round > 0 || pass.RetryAt != ""), err
}

func (s *Service) syncDailyOHLCV(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, ohlcvBudget)
	defer cancel()
	started := s.now()
	ctx = context.WithValue(ctx, ohlcvWindowKey{}, ohlcvWindow{started, ohlcvBudget})
	lock := ohlcvPrefix + "backfill:lock"
	token, acquired, err := s.store().Acquire(ctx, lock, 90*time.Second)
	if err != nil || !acquired {
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), lock, token)
	if stopped, err := s.store().Get(ctx, ohlcvPrefix+"stopped", nil); err != nil || stopped {
		return
	}
	status := M{}
	if _, err := s.store().Get(ctx, ohlcvPrefix+"status", &status); err != nil {
		return
	}
	backfill := status["backfilledAt"] == nil
	cursorKey := ohlcvPrefix + "backfill:cursor"
	pass := dailyCursor{Failed: []string{}}
	slot := ""
	if backfill {
		// Freeze the priority-ordered list so new registry entries cannot shift an in-progress cursor.
		if ok, err := s.store().Get(ctx, ohlcvPrefix+"backfill:universe", &pass.Tickers); err != nil {
			return
		} else if !ok {
			pass.Tickers = s.dailyTickers(ctx)
			if s.store().SetShared(ctx, ohlcvPrefix+"backfill:universe", pass.Tickers, ohlcvTTL) != nil {
				return
			}
		}
		if _, err := s.store().Get(ctx, cursorKey, &pass.Index); err != nil {
			return
		}
		for _, ticker := range arr(status["failed"]) {
			pass.Failed = append(pass.Failed, str(ticker))
		}
	} else {
		at := expectedDailyPass(s.now())
		if at.IsZero() {
			return
		}
		slot = at.Format("2006-01-02")
		cursorKey = ohlcvPrefix + "daily:cursor"
		if _, err := s.store().Get(ctx, cursorKey, &pass); err != nil {
			return
		}
		// Finish a reserved pass even if the next weekday slot has arrived.
		if pass.Date != "" {
			var done bool
			if _, err := s.store().Get(ctx, dailyDoneKey(pass.Date), &done); err != nil {
				return
			}
			if done {
				pass = dailyCursor{}
			}
		}
		if pass.Date == "" {
			var done bool
			if _, err := s.store().Get(ctx, dailyDoneKey(slot), &done); err != nil || done {
				return
			}
			pass = dailyCursor{Date: slot, Tickers: s.dailyTickers(ctx), Failed: []string{}}
			if s.store().SetShared(ctx, cursorKey, pass, ohlcvTTL) != nil {
				return
			}
		}
		// shortcut: self-heal for dates marked done under the pre-retry key "daily:<date>"; delete after the first deployed week.
		if pass.Round == 0 && pass.RetryAt == "" {
			var oldDone bool
			if _, err := s.store().Get(ctx, ohlcvPrefix+"daily:"+pass.Date, &oldDone); err != nil {
				return
			}
			if oldDone { // its first round is long over, so go straight to one final retry of what is missing
				pass.Index, pass.Round, pass.RetryAt = len(pass.Tickers), dailyRetryRounds-1, iso(s.now())
			}
		}
		if pass.Index >= len(pass.Tickers) && !s.settleDailyPass(ctx, cursorKey, &pass, slot, status) {
			return
		}
	}
	for pass.Index < len(pass.Tickers) {
		if !s.requestFits(ctx, 0, 0) {
			return
		}
		ticker := pass.Tickers[pass.Index]
		period := "1y"
		if _, ok := s.dailySeries(ctx, ticker); !backfill && ok {
			period = "5d"
		}
		value, dropped, fetchErr := s.fetchDailyRows(ctx, ticker, period)
		if errors.Is(fetchErr, errOHLCVBudget) || errors.Is(fetchErr, core.ErrCacheBusy) {
			return
		}
		if errors.Is(fetchErr, errOHLCVRateLimited) || errors.Is(fetchErr, core.ErrCircuitOpen) || errors.Is(fetchErr, core.ErrSourceCooldown) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if !backfill {
			pass.noteDropped(ticker, dropped)
		}
		if fetchErr == nil {
			// A cache outage must not advance the cursor and silently lose a successful fetch.
			if s.saveDaily(ctx, ticker, value) != nil {
				return
			}
		} else {
			key := "ohlcv_backfill_failed"
			if !backfill {
				key = "ohlcv_daily_failed"
			}
			core.Logger(s.app).Warn(key, "ticker", ticker, "error_class", publicErrorClass(fetchErr))
			if !slices.Contains(pass.Failed, ticker) {
				pass.Failed = append(pass.Failed, ticker)
			}
		}
		pass.Index++
		if backfill {
			status["count"], status["failed"] = pass.Index-len(pass.Failed), pass.Failed
			if s.store().SetShared(ctx, ohlcvPrefix+"status", status, ohlcvTTL) != nil || s.store().SetShared(ctx, cursorKey, pass.Index, ohlcvTTL) != nil {
				return
			}
		} else if s.store().SetShared(ctx, cursorKey, pass, ohlcvTTL) != nil {
			return
		}
	}
	if !backfill {
		s.settleDailyPass(ctx, cursorKey, &pass, slot, status)
		return
	}
	status["backfilledAt"], status["count"], status["failed"] = iso(s.now()), pass.Index-len(pass.Failed), pass.Failed
	_ = s.store().SetShared(ctx, ohlcvPrefix+"status", status, ohlcvTTL)
}

func longDailyKey(ticker string) string { return "public:long-daily:v1:" + ticker }

// Longer history is loaded by a signed-in kick or the store pre-warm, under its own key so the 72-hour bars provider never re-stamps it.
// fetched reports whether this call wrote a new snapshot rather than finding one.
func (s *Service) ensureLongDailyBars(ctx context.Context, ticker string) (fetched bool, err error) {
	key := longDailyKey(ticker)
	if hit, err := s.store().Get(ctx, key, nil); err != nil || hit {
		return false, err
	}
	token, acquired, err := s.store().Acquire(ctx, key+":sync", 40*time.Second)
	if err != nil {
		return false, err
	}
	if !acquired {
		return false, core.ErrCacheBusy
	}
	defer s.store().Release(context.WithoutCancel(ctx), key+":sync", token)
	if hit, err := s.store().Get(ctx, key, nil); err != nil || hit {
		return false, err
	}
	value, err := s.fetchDailyOHLCV(ctx, ticker, "5y")
	if errors.Is(err, errDailyUnknown) { // only an upstream 404 proves absence; a rejected 2xx payload is transient
		_ = s.store().SetShared(context.WithoutCancel(ctx), feedNegativeKey(barInput{ticker, "US", "1d", 0}), true, feedNegativeTTL)
	}
	if err != nil {
		return false, err
	}
	bars := arr(value["bars"])
	value["bars"], value["slot"], value["fetchedAt"] = bars[max(0, len(bars)-1000):], publicSlot(s.now()), iso(s.now())
	ttl := longDailyPhase(ticker, s.now())
	if ttl < 24*time.Hour {
		ttl += longDailyTTL
	}
	if err := s.store().SetShared(ctx, key, value, ttl); err != nil {
		return false, err
	}
	return true, nil
}

// longDailyResult keeps the long snapshot authoritative for history, so a corrected or split-adjusted refresh is not
// overwritten by stale store bars; only the store's bars from the snapshot's last session on overlay it, plus dates the snapshot lacks.
func (s *Service) longDailyResult(in barInput, long M, series ohlcvSeries, stored bool) M {
	day := func(raw any) (int64, bool) {
		at := parseISO(obj(raw)["time"])
		return at.UTC().Truncate(24 * time.Hour).Unix(), !at.IsZero()
	}
	byDate := map[int64]any{}
	lastLong := int64(math.MinInt64)
	for _, raw := range arr(long["bars"]) {
		if d, ok := day(raw); ok {
			byDate[d], lastLong = raw, max(lastLong, d)
		}
	}
	if stored {
		for _, raw := range arr(series.bars(len(series.T))["bars"]) {
			if d, ok := day(raw); ok {
				if _, held := byDate[d]; !held || d >= lastLong {
					byDate[d] = raw
				}
			}
		}
	}
	dates := slices.Sorted(maps.Keys(byDate))
	bars := []any{}
	for _, at := range dates[max(0, len(dates)-in.count):] {
		bars = append(bars, byDate[at])
	}
	result := M{"bars": bars, "source": long["source"], "delayed": true, "asOf": long["asOf"], "fetchedAt": long["fetchedAt"], "slot": long["slot"], "cached": true}
	if stored {
		result["source"], result["asOf"], result["fetchedAt"], result["slot"] = series.Source, series.AsOf, series.UpdatedAt, publicSlot(parseISO(series.UpdatedAt))
		result["readAt"] = series.lastRead()
	}
	result["stale"] = dailyStale(s.now(), str(result["asOf"]))
	result["partial"] = len(bars) < in.count
	result["text"] = barsText(in, bars)
	return result
}
