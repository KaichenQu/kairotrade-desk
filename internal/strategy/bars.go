package strategy

import (
	"context"
	"errors"
	"sort"
	"time"

	"kairotrade/internal/market"
	"kairotrade/internal/scan"
)

var ErrUnavailable = errors.New("strategies unavailable")

type BarBatch struct {
	Bars   map[string][]Bar
	Errors map[string]error
}
type BarSource interface {
	Fetch(context.Context, []string, time.Time, time.Time) (BarBatch, error)
}
type scanBars struct{ data *scan.Data }

func (b scanBars) Fetch(ctx context.Context, symbols []string, start, end time.Time) (BarBatch, error) {
	out := BarBatch{Bars: map[string][]Bar{}, Errors: map[string]error{}}
	// Raw SIP includes extended hours. Split long-lived positions into windows
	// that stay below the provider adapter's per-symbol and pagination bounds.
	if end.Sub(start) > 90*24*time.Hour {
		for from := start; from.Before(end); {
			next := from.AddDate(0, 0, 60)
			until := end
			if next.Before(end) {
				until = next.Add(-time.Second)
			}
			batch, err := b.Fetch(ctx, symbols, from, until)
			if err != nil {
				return out, err
			}
			for symbol, bars := range batch.Bars {
				for _, bar := range bars {
					if !bar.Time.Before(from) && !bar.Time.After(until) {
						out.Bars[symbol] = append(out.Bars[symbol], bar)
					}
				}
			}
			for symbol, err := range batch.Errors {
				out.Errors[symbol] = err
			}
			from = next
		}
		return out, nil
	}
	fetch := func(group []string) (map[string][]Bar, error) {
		rows := map[string][]Bar{}
		err := b.data.WalkStrategyBars(ctx, group, start, end, func(symbol string, values []scan.Bar) error {
			for _, r := range values {
				rows[symbol] = append(rows[symbol], Bar{Time: r.Time, Open: r.Open, High: r.High, Low: r.Low, Close: r.Close, Volume: r.Volume})
			}
			return nil
		})
		return rows, err
	}
	for offset := 0; offset < len(symbols); offset += scan.HistoryBatchSize {
		group := symbols[offset:min(offset+scan.HistoryBatchSize, len(symbols))]
		rows, err := fetch(group)
		var rejected *scan.RejectedRequest
		if errors.As(err, &rejected) {
			// Discard any partial pages from the rejected batch before refetching.
			for _, symbol := range group {
				single, e := fetch([]string{symbol})
				if errors.As(e, &rejected) {
					out.Errors[symbol] = e
					continue
				}
				if errors.Is(e, scan.ErrUnavailable) {
					return out, ErrUnavailable
				}
				if e != nil {
					return out, e
				}
				out.Bars[symbol] = single[symbol]
			}
			continue
		}
		if errors.Is(err, scan.ErrUnavailable) {
			return out, ErrUnavailable
		}
		if err != nil {
			return out, err
		}
		for symbol, values := range rows {
			out.Bars[symbol] = values
		}
	}
	return out, nil
}

// tradingStart includes today's trading date, even before its session opens.
func tradingStart(now time.Time, count int) (time.Time, error) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.Time{}, ErrUnavailable
	}
	local := now.In(zone)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	first, last := market.EquityCalendarYears()
	for count > 0 {
		if day.Year() < first || day.Year() > last {
			return time.Time{}, ErrUnavailable
		}
		if _, ok := market.EquityClose(day); ok {
			count--
		}
		if count > 0 {
			day = day.AddDate(0, 0, -1)
		}
	}
	return day, nil
}

func sessionBars(rows []Bar, now time.Time) []Bar {
	out := []Bar{}
	for _, b := range rows {
		close, ok := market.EquityClose(b.Time)
		if !ok {
			continue
		}
		// Early-close sessions still open at 09:30 ET.
		open := time.Date(close.Year(), close.Month(), close.Day(), 9, 30, 0, 0, close.Location())
		if b.Time.Before(open) || b.Time.Add(30*time.Minute).After(close) || b.Time.Sub(open)%(30*time.Minute) != 0 {
			continue
		}
		if b.Time.Add(30 * time.Minute).After(now.Add(-16 * time.Minute)) {
			continue
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func universe(candidates, followed []string) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(symbol string) {
		if symbol != "" && !seen[symbol] {
			seen[symbol] = true
			out = append(out, symbol)
		}
	}
	for _, group := range [][]string{{"SPY", "QQQ", "IWM", "DIA"}, candidates} {
		for _, symbol := range group {
			if len(out) < 60 {
				add(symbol)
			}
		}
	}
	for _, symbol := range followed {
		add(symbol)
	}
	return out
}

// fetchWindows extends only followed symbols that need an older immutable entry.
func (s *Service) fetchWindows(ctx context.Context, symbols []string, start, end time.Time, starts map[string]time.Time) (BarBatch, error) {
	groups := map[time.Time][]string{}
	for _, symbol := range symbols {
		from := start
		if earlier, ok := starts[symbol]; ok {
			from = earlier
		}
		groups[from] = append(groups[from], symbol)
	}
	dates := make([]time.Time, 0, len(groups))
	for from := range groups {
		dates = append(dates, from)
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i].Before(dates[j]) })
	out := BarBatch{Bars: map[string][]Bar{}, Errors: map[string]error{}}
	for _, from := range dates {
		batch, err := s.source.Fetch(ctx, groups[from], from, end)
		if err != nil {
			return out, err
		}
		for symbol, bars := range batch.Bars {
			out.Bars[symbol] = bars
		}
		for symbol, err := range batch.Errors {
			out.Errors[symbol] = err
		}
	}
	return out, nil
}
