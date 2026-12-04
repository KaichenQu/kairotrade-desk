package market

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	"kairotrade/internal/core"
)

// IntradaySpark returns the scheduled 5-minute spark series for ticker (timestamp, close, previousClose) with the
// snapshot's fetchedAt and stale state, or nil when none is stored. It reads the store only; research never triggers a fetch.
func (s *Service) IntradaySpark(ctx context.Context, ticker string) M {
	saved := s.publicSnapshot(ctx, kindSpark, ticker+":1d")
	series := obj(saved[ticker])
	if series == nil {
		return nil
	}
	series["fetchedAt"] = saved["fetchedAt"]
	now := s.now()
	slot := saved["slot"]
	if slot == nil {
		if fetched := parseISO(saved["fetchedAt"]); !fetched.IsZero() && !fetched.After(now.Add(time.Minute)) {
			slot = publicSlot(fetched, sparkCadence(now, "1d"))
		}
	}
	series["stale"] = missedWindow(slot, now, sparkCadence(now, "1d")) || observedSparkStale(ticker, series, now)
	return series
}

// DailyBars returns up to count stored daily bars for a US ticker, oldest first, or nil when the store has none.
func (s *Service) DailyBars(ctx context.Context, ticker string, count int) []any {
	return arr(s.DailySnapshot(ctx, ticker, count)["bars"])
}

// DailySnapshot retains the stored daily quote's observation time alongside its bars.
func (s *Service) DailySnapshot(ctx context.Context, ticker string, count int) M {
	series, ok := s.dailySeries(ctx, ticker)
	if !ok || len(series.T) == 0 {
		return nil
	}
	value := series.bars(count)
	if series.UpdatedAt != "" {
		value["fetchedAt"] = series.UpdatedAt
	}
	return value
}

// StoredTicker reports whether ticker is a known store ticker: the logo, home, sector-leader and hot universes.
func StoredTicker(ticker string) bool {
	return slices.Contains(dailyUniverse, ticker) || slices.Contains(homeDailyUniverse(), ticker) || slices.Contains(leaderTickers(), ticker) || slices.Contains(hotUniverse, ticker)
}

// SectorETFs lists the 11 sector ETFs as ticker and localized label, in heatmap order.
func SectorETFs(lang core.Language) [][2]string {
	out := make([][2]string, 0, len(sectors))
	for _, sector := range sectors {
		out = append(out, [2]string{sector.ticker, sector.label.Text(lang)})
	}
	return out
}

// ResearchDailyQuote shares the daily feed's reservation and stop checks, returning the raw quote response.
func (s *Service) ResearchDailyQuote(ctx context.Context, ticker string) (M, error) {
	if core.UserFrom(ctx).ID == "" {
		return nil, core.ErrSourceCooldown
	}
	// Bound queueing and the exchange together, including callers without a deadline.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	release, err := s.reserveDailyRequest(ctx)
	for errors.Is(err, core.ErrCacheBusy) && s.requestFits(ctx, 50*time.Millisecond, 0) {
		if err = s.ohlcvSleep(ctx, 50*time.Millisecond); err != nil {
			return nil, err
		}
		release, err = s.reserveDailyRequest(ctx)
	}
	if err != nil {
		return nil, err
	}
	defer release()
	var data M
	err = s.getJSON(ctx, "https://query1.finance.yahoo.com/v8/finance/chart/"+url.PathEscape(ticker)+"?range=3mo&interval=1d", 8*time.Second, &data, core.UpstreamCall{SkipRateLimitRetry: true})
	if errors.Is(err, errOHLCVRateLimited) || errors.Is(err, core.ErrCircuitOpen) {
		s.stopYahoo(ctx, "research", err)
	}
	return data, err
}
