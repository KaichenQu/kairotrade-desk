package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Kind and id are cache-key material ("public:scheduled:v1:<kind>:<id>"): renaming either orphans stored snapshots.
const (
	kindCOT        = "official-cot"
	kindCalendar   = "official-calendar"
	kindMacro      = "official-macro"
	kindSECTickers = "official-sec-tickers"
	kindSECFilings = "official-sec-filings"
	kindSECForm4   = "official-sec-form4"
	kindAnalyst    = "analyst"
	kindQuote      = "quote"
	kindSpark      = "spark"
	kindNews       = "news"
	kindBars       = "bars"
	// registrySEC only names a registry: symbols asked for by /api/filings, synced as CIK ids under kindSECFilings.
	registrySEC      = "official-sec"
	registryLongBars = "bars-long"
)

// Provider is one scheduled public source: which ids to refresh, how to load one, and how long the snapshot lives.
type Provider interface {
	Kind() string
	IDs(ctx context.Context) []string
	Fetch(ctx context.Context, id string) (M, error)
	Retention() time.Duration
	Cadence(now time.Time) time.Duration
}

type publicProvider struct {
	kind      string
	retention time.Duration
	ids       func(context.Context) []string
	fetch     func(context.Context, string) (M, error)
	cadence   func(time.Time) time.Duration
}

func (p publicProvider) Kind() string                                    { return p.kind }
func (p publicProvider) IDs(ctx context.Context) []string                { return p.ids(ctx) }
func (p publicProvider) Fetch(ctx context.Context, id string) (M, error) { return p.fetch(ctx, id) }
func (p publicProvider) Retention() time.Duration                        { return p.retention }

func (p publicProvider) Cadence(now time.Time) time.Duration {
	if p.cadence != nil {
		return p.cadence(now)
	}
	return 12 * time.Hour
}

var marketLocation = func() *time.Location {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		slog.Warn("market_timezone_unavailable")
		return nil
	}
	return location
}()

func intradaySparkCadence(now time.Time) time.Duration {
	if marketLocation == nil {
		return 15 * time.Minute
	}
	local := now.In(marketLocation)
	if local.Weekday() != time.Saturday && local.Weekday() != time.Sunday && local.Hour() >= 4 && local.Hour() < 20 {
		return 150 * time.Second
	}
	return 15 * time.Minute
}

func sparkCadence(now time.Time, rangeName string) time.Duration {
	if rangeName == "1d" {
		return intradaySparkCadence(now)
	}
	return 12 * time.Hour
}

func onlyID(id string) func(context.Context) []string {
	return func(context.Context) []string { return []string{id} }
}

func ignoreID(load func(context.Context) (M, error)) func(context.Context, string) (M, error) {
	return func(ctx context.Context, _ string) (M, error) { return load(ctx) }
}

// publicProviders lists the scheduled sources in refresh order. SEC filings ids are read from the tickers snapshot,
// so filings must stay after tickers.
func (s *Service) publicProviders() []Provider {
	return []Provider{
		intradaySparkProvider{publicProvider{kindSpark, publicSnapshotTTL, s.intradaySparkIDs, s.fetchSpark, intradaySparkCadence}, s},
		publicProvider{kindCOT, officialStale, onlyID("us"), ignoreID(s.fetchCOT), nil},
		publicProvider{kindCalendar, officialStale, onlyID("us"), ignoreID(s.fetchCalendar), nil},
		publicProvider{kindMacro, officialStale, onlyID("us"), ignoreID(s.fetchMacro), nil},
		publicProvider{kindSECTickers, officialStale, onlyID("us"), ignoreID(s.fetchSECTickers), nil},
		publicProvider{kindSECFilings, officialStale, s.secFilingIDs, s.fetchSECFilings, nil},
		publicProvider{kindQuote, publicSnapshotTTL, s.quoteIDs, s.fetchQuote, nil},
		publicProvider{kindSpark, publicSnapshotTTL, s.sparkIDs, s.fetchScheduledSpark, nil},
		publicProvider{kindNews, publicSnapshotTTL, s.newsIDs, s.fetchScheduledNews, func(time.Time) time.Duration { return newsCadence }},
		publicProvider{kindBars, publicSnapshotTTL, s.barIDs, s.fetchScheduledBars, nil},
		publicProvider{kindSECForm4, officialStale, s.form4IDs, s.fetchSECForm4, nil},
		publicProvider{kindAnalyst, publicSnapshotTTL, s.analystIDs, s.fetchAnalyst, nil},
	}
}

// Only intraday sparks use the batch hook; all other sources retain their per-id fetch.
type batchProvider interface {
	Provider
	FetchBatch(context.Context, []string) (map[string]M, error)
}

type intradaySparkProvider struct {
	Provider
	service *Service
}

func (p intradaySparkProvider) FetchBatch(ctx context.Context, ids []string) (map[string]M, error) {
	tickers := make([]string, 0, len(ids))
	for _, id := range ids {
		ticker, _, _ := strings.Cut(id, ":")
		tickers = append(tickers, ticker)
	}
	data, err := p.service.loadSpark(ctx, tickers, "1d", "5m")
	if err != nil {
		return nil, err
	}
	values := map[string]M{}
	for _, ticker := range tickers {
		if series := obj(data[ticker]); arr(series["timestamp"]) != nil && arr(series["close"]) != nil {
			values[ticker+":1d"] = M{ticker: series}
		}
	}
	return values, nil
}

func (s *Service) secFilingIDs(ctx context.Context) []string {
	tickers := s.publicSnapshot(ctx, kindSECTickers, "us")
	if tickers == nil {
		return nil
	}
	seenCIK := map[int64]bool{}
	ids := []string{}
	for _, symbol := range s.publicEntries(ctx, registrySEC, []string{"NVDA"}) {
		company := obj(obj(tickers["tickers"])[strings.ReplaceAll(symbol, ".", "-")])
		cik := int64(n(company["cik"]))
		if cik <= 0 || seenCIK[cik] {
			continue
		}
		seenCIK[cik] = true
		ids = append(ids, fmt.Sprintf("%010d", cik))
	}
	return ids
}

func (s *Service) fetchSECFilings(ctx context.Context, id string) (M, error) {
	cik, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, err
	}
	return s.fetchSECSubmissions(ctx, cik)
}

// Scheduled by default, so handlers need not spend registry slots on them.
func quoteDefaults() []string {
	return append(append(slices.Clone(defaultPublicSymbols), quoteScheduled()...), tileQuoteUniverse...)
}

func quoteScheduled() []string {
	symbols := []string{}
	for _, sector := range sectors {
		symbols = append(symbols, sector.ticker)
	}
	return append(symbols, leaderTickers()...)
}

var sparkDefaults = func() []string {
	ids := []string{"NVDA:1mo", "SPY:1mo"}
	for _, sector := range sectors {
		ids = append(ids, sector.ticker+":1mo")
	}
	// Registry appends must not write into these shared defaults.
	return slices.Clip(ids)
}()

func intradayCore() []string {
	symbols := []string{"NVDA", "SPY", "QQQ", "DIA", "IWM", "VTI", "RSP", "MES=F", "MNQ=F", "MGC=F", "MCL=F"}
	for _, sector := range sectors {
		symbols = append(symbols, sector.ticker)
	}
	return symbols
}

func sparkIDsFor(tickers []string) []string {
	ids := make([]string, 0, len(tickers))
	for _, ticker := range tickers {
		ids = append(ids, ticker+":1d")
	}
	return ids
}

func intradaySparkDefaults() []string {
	return sparkIDsFor(append(intradayCore(), leaderTickers()...))
}

func (s *Service) quoteIDs(ctx context.Context) []string {
	symbols := append(s.scanHotSymbols(ctx), s.watchPickSymbols(ctx)...)
	symbols = append(symbols, s.publicEntries(ctx, kindQuote, defaultPublicSymbols)...)
	symbols = append(symbols, quoteScheduled()...)
	symbols = append(symbols, tileQuoteUniverse...)
	seen := map[string]bool{}
	ids := []string{}
	for _, ticker := range symbols {
		if !seen[ticker] {
			seen[ticker] = true
			ids = append(ids, ticker)
		}
	}
	return ids
}

func (s *Service) sparkIDs(ctx context.Context) []string {
	ids := []string{}
	for _, id := range s.publicEntries(ctx, kindSpark, sparkDefaults) {
		parts := strings.Split(id, ":")
		if len(parts) == 2 && symbolRE.MatchString(parts[0]) && ranges[parts[1]] && parts[1] != "1d" {
			ids = append(ids, id)
		}
	}
	return ids
}

// Order is the shed order on a 429: leaders sit last so registered favorites refresh before them.
func (s *Service) intradaySparkIDs(ctx context.Context) []string {
	ids := []string{}
	seen := map[string]bool{}
	add := func(id string) {
		ticker, rangeName, _ := strings.Cut(id, ":")
		if !seen[id] && symbolRE.MatchString(ticker) && rangeName == "1d" {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, id := range s.publicEntries(ctx, kindSpark, sparkIDsFor(slices.Concat(intradayCore(), s.scanHotSymbols(ctx), s.watchPickSymbols(ctx)))) {
		add(id)
	}
	for _, id := range sparkIDsFor(leaderTickers()) {
		add(id)
	}
	return ids
}

func (s *Service) fetchSpark(ctx context.Context, id string) (M, error) {
	ticker, rangeName, _ := strings.Cut(id, ":")
	interval := "1d"
	if rangeName == "1d" {
		interval = "5m"
	}
	return s.loadSpark(ctx, []string{ticker}, rangeName, interval)
}

// News is skipped entirely until Finnhub is configured.
func (s *Service) newsIDs(context.Context) []string {
	if s.app.Get("FINNHUB_API_KEY", "") == "" {
		return nil
	}
	return []string{"general", "forex", "crypto", "merger"}
}

func (s *Service) fetchScheduledNews(ctx context.Context, category string) (M, error) {
	result, err := s.loadNews(ctx, category)
	if err != nil {
		return nil, err
	}
	if result.Stale {
		return nil, errors.New("stale news source")
	}
	translated := s.translator.translate(arr(result.Value["articles"]))
	// Translation may finish asynchronously; only the scheduled worker waits.
	if translated["translationStatus"] == "pending" {
		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for translated["translationStatus"] == "pending" {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-deadline.C:
				s.tagNewsTickers(ctx, arr(translated["articles"]))
				return M{"articles": translated["articles"], "translationStatus": "pending", "fetchedAt": result.Value["fetchedAt"]}, nil
			case <-ticker.C:
				translated = s.translator.translate(arr(result.Value["articles"]))
			}
		}
	}
	s.tagNewsTickers(ctx, arr(translated["articles"]))
	translated["fetchedAt"] = result.Value["fetchedAt"]
	return translated, nil
}

func (s *Service) barIDs(ctx context.Context) []string {
	ids := []string{}
	longIDs := s.publicEntries(ctx, registryLongBars, nil)
	defaults := []string{"US:NVDA:1d", "US:SPY:1d", "NASDAQ:NVDA:1d"}
	// A fixed snapshot fallback also covers anonymous reads beyond the bounded store.
	for _, root := range futuresSeries {
		for _, tf := range storedTimeframes {
			defaults = append(defaults, root+":"+tf)
		}
	}
	for _, id := range s.publicEntries(ctx, kindBars, append(defaults, longIDs...)) {
		parts := strings.Split(id, ":")
		if len(parts) == 3 && exchangeRE.MatchString(parts[0]) && instrumentRE.MatchString(parts[1]) && intervals[parts[2]] != "" {
			if parts[0] == "US" && parts[2] == "1d" {
				_, stored := s.dailySeries(ctx, parts[1])
				if stored || StoredTicker(parts[1]) {
					continue
				}
			}
			ids = append(ids, id)
		}
	}
	return ids
}

// fetchScheduledBars fills asOf from the last bar when the feed does not report one.
func (s *Service) fetchScheduledBars(ctx context.Context, id string) (M, error) {
	parts := strings.Split(id, ":")
	if parts[0] == "US" && parts[2] == "1d" {
		value, err := s.fetchDailyOHLCV(ctx, parts[1], "1y")
		if err != nil {
			return nil, err
		}
		if err := s.saveDaily(ctx, parts[1], value); err != nil {
			return nil, err
		}
		return value, nil
	}
	count := 300
	if defaultSeries(id) || slices.Contains(s.publicEntries(ctx, registryLongBars, nil), id) {
		count = 1000
	}
	value, err := s.loadBars(ctx, barInput{symbol: parts[1], exchange: parts[0], interval: parts[2], count: count})
	if err != nil || value == nil {
		return value, err
	}
	if value["asOf"] == nil {
		if bars := arr(value["bars"]); len(bars) > 0 {
			value["asOf"] = obj(bars[len(bars)-1])["time"]
		}
	}
	return value, nil
}
