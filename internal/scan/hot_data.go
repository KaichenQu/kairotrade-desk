package scan

import (
	"context"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"kairotrade/internal/market"
)

type HotMover struct {
	Symbol                                                           string
	PreviousClose, PreviousDollarVolume, Price, Volume, DollarVolume float64
}
type HotSymbol struct {
	Symbol string   `json:"symbol"`
	Reason string   `json:"reason"`
	GapPct *float64 `json:"gapPct"`
}
type HotList struct {
	Date        string      `json:"date"`
	GeneratedAt time.Time   `json:"generatedAt"`
	Symbols     []HotSymbol `json:"symbols"`
}
type HotSource interface {
	Premarket(context.Context, time.Time) ([]HotMover, error)
}

func SelectHot(movers []HotMover) []HotSymbol {
	type ranked struct {
		HotSymbol
		score float64
	}
	rankedMovers := []ranked{}
	for _, m := range movers {
		if m.Symbol == "" || m.PreviousClose < HotMinPreviousClose || m.PreviousDollarVolume < HotMinPreviousDollarVolume || !positive(m.PreviousClose) || !positive(m.PreviousDollarVolume) || !positive(m.Price) || !positive(m.Volume) || !positive(m.DollarVolume) {
			continue
		}
		gap := (m.Price/m.PreviousClose - 1) * 100
		score := math.Abs(gap) * m.DollarVolume
		if math.Abs(gap)+1e-12 < HotMinGapPercent || !positive(score) {
			continue
		}
		rounded := math.Round(gap*100) / 100
		rankedMovers = append(rankedMovers, ranked{HotSymbol{m.Symbol, "gap", &rounded}, score})
	}
	sort.Slice(rankedMovers, func(i, j int) bool {
		if rankedMovers[i].score != rankedMovers[j].score {
			return rankedMovers[i].score > rankedMovers[j].score
		}
		return rankedMovers[i].Symbol < rankedMovers[j].Symbol
	})
	out := []HotSymbol{}
	seen := map[string]bool{}
	for _, m := range rankedMovers {
		if !seen[m.Symbol] {
			out = append(out, m.HotSymbol)
			seen[m.Symbol] = true
		}
		if len(out) == HotMaxSymbols {
			break
		}
	}
	return out
}
func previousTradeDate(day time.Time) (time.Time, error) {
	for i := 1; i <= 8; i++ {
		previous := day.AddDate(0, 0, -i)
		if _, open := market.EquityClose(previous); open {
			return previous, nil
		}
	}
	return time.Time{}, ErrUnavailable
}

// Premarket deliberately reads extended-hours prices and volume, independently of daily-bar aggregation.
func (d *Data) Premarket(ctx context.Context, day time.Time) (out []HotMover, err error) {
	if !d.configured() {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, ComputeTimeout)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			out = nil
		}
	}()
	day, err = TradeDate(day)
	if err != nil {
		return nil, err
	}
	current, err := DateAt(d.now())
	if err != nil {
		return nil, err
	}
	if _, open := market.EquityClose(day); !open || day.After(current) {
		return nil, ErrUnavailable
	}
	previous, err := previousTradeDate(day)
	if err != nil {
		return nil, err
	}
	start := day.Add(HotStartMinute * time.Minute)
	open := day.Add(EquityOpenMinute * time.Minute)
	cutoff := minTime(open, d.now().Add(-DelayedCutoff))
	tradeCutoff := minTime(open, d.now().Add(-HotSnapshotDelay))
	end := cutoff.Truncate(time.Minute).Add(-time.Second)
	if end.Before(start) {
		return nil, ErrUnavailable
	}
	assets, err := d.universe(ctx)
	if err != nil {
		return nil, err
	}
	out = []HotMover{}
	snapshotsAvailable := true
	for offset := 0; offset < len(assets); offset += SnapshotBatchSize {
		batch := assets[offset:min(len(assets), offset+SnapshotBatchSize)]
		symbols := []string{}
		qualified := map[string]Bar{}
		for _, a := range batch {
			symbols = append(symbols, a.Symbol)
		}
		err = d.walkBars(ctx, symbols, previous, day.Add(-time.Second), "1Day", func(symbol string, bars []Bar) error {
			for _, bar := range bars {
				if sameDay(bar.Time, previous) && bar.Close >= HotMinPreviousClose && positive(bar.Close) && validVolume(bar.Volume) && bar.Close*bar.Volume >= HotMinPreviousDollarVolume {
					qualified[symbol] = bar
					break
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		symbols = nil
		for _, a := range batch {
			if _, ok := qualified[a.Symbol]; ok {
				symbols = append(symbols, a.Symbol)
			}
		}
		if len(symbols) == 0 {
			continue
		}
		snapshots := map[string]snapshot{}
		if snapshotsAvailable {
			var status int
			snapshots, status, err = d.snapshots(ctx, symbols)
			if err != nil {
				if status != 400 && status != 403 && status != 422 {
					return nil, err
				}
				snapshotsAvailable = false
				snapshots = map[string]snapshot{}
			}
		}
		err = d.walkBars(ctx, symbols, start, end, "1Min", func(symbol string, bars []Bar) error {
			m := HotMover{Symbol: symbol, PreviousClose: qualified[symbol].Close, PreviousDollarVolume: qualified[symbol].Close * qualified[symbol].Volume}
			var last time.Time
			for _, bar := range bars {
				if bar.Time.Before(start) || bar.Time.Add(time.Minute).After(cutoff) {
					continue
				}
				if !validBar(bar) || (!last.IsZero() && !bar.Time.After(last)) || bar.Volume > 0 && !positive(bar.VWAP) {
					return nil
				}
				last = bar.Time
				m.Price = bar.Close
				m.Volume += bar.Volume
				m.DollarVolume += bar.VWAP * bar.Volume
			}
			trade := snapshots[symbol].LatestTrade
			if positive(trade.Price) && !trade.Time.Before(start) && trade.Time.Before(open) && !trade.Time.After(tradeCutoff) {
				m.Price = trade.Price
			}
			if positive(m.Volume) && positive(m.DollarVolume) && positive(m.Price) {
				out = append(out, m)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return d.withoutSplitMovers(ctx, day, out)
}

// Corporate actions are included in Alpaca's Free plan. Query the selected names in one batch;
// process_date differs from ex_date, so do not restrict the query to today's process date.
func (d *Data) withoutSplitMovers(ctx context.Context, day time.Time, movers []HotMover) ([]HotMover, error) {
	selected := SelectHot(movers)
	if len(selected) == 0 {
		return movers, nil
	}
	symbols := make([]string, 0, len(selected))
	for _, item := range selected {
		symbols = append(symbols, item.Symbol)
	}
	type split struct {
		Symbol    string `json:"symbol"`
		NewSymbol string `json:"new_symbol"`
		ExDate    string `json:"ex_date"`
	}
	var response struct {
		Actions struct {
			Forward []split `json:"forward_splits"`
			Reverse []split `json:"reverse_splits"`
		} `json:"corporate_actions"`
		Next string `json:"next_page_token"`
	}
	_, err := d.get(ctx, d.dataURL, "/v1/corporate-actions", url.Values{
		"symbols": {strings.Join(symbols, ",")}, "types": {"forward_split,reverse_split"},
		"start": {day.AddDate(0, 0, -90).Format("2006-01-02")}, "end": {day.AddDate(0, 0, 7).Format("2006-01-02")}, "limit": {"1000"}, "data_quality": {"all"},
	}, &response)
	if err != nil {
		return nil, scanFailure("corporate_actions", err)
	}
	if response.Next != "" {
		return nil, scanFailure("corporate_actions", ErrUnavailable)
	}
	excluded := map[string]bool{}
	for _, action := range append(response.Actions.Forward, response.Actions.Reverse...) {
		if action.ExDate == day.Format("2006-01-02") {
			excluded[action.Symbol] = true
			excluded[action.NewSymbol] = true
		}
	}
	// Do not backfill unverified names from below the selected twelve.
	allowed := map[string]bool{}
	for _, symbol := range symbols {
		allowed[symbol] = !excluded[symbol]
	}
	out := []HotMover{}
	for _, mover := range movers {
		if allowed[mover.Symbol] {
			out = append(out, mover)
		}
	}
	return out, nil
}
