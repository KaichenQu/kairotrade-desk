package market

import (
	"context"
	"errors"
	"kairotrade/internal/core"
	"log/slog"
	"slices"
	"strings"
	"time"
)

const maxDailyTickers = 400
const maxOwnerWatchlist = 50

// SetOHLCVWatchlist installs the accounts hook before workers start. Rows are [symbol, exchange].
func (s *Service) SetOHLCVWatchlist(load func(context.Context) ([][2]string, error)) {
	s.watchlist = load
}
func watchlistDaily(row [2]string) bool {
	return (row[1] == "US" || usListedExchanges[row[1]]) && fallbackRE.MatchString(row[0])
}
func watchlistFuture(row [2]string) bool {
	return slices.Contains([]string{"CME_MINI", "CME", "CBOT_MINI", "CBOT", "COMEX_MINI", "COMEX", "NYMEX"}, row[1]) && instrumentRE.MatchString(row[0])
}
func (s *Service) ownerOHLCVWatchlist(ctx context.Context) [][2]string {
	rows := s.seriesIndex(ctx)["watchlist"].Watchlist
	return rows[:min(len(rows), maxOwnerWatchlist)]
}

// The caller holds seriesLock for this index's entire read-modify-write pass.
func (s *Service) syncOHLCVWatchlist(ctx context.Context, index ohlcvIndex) {
	if s.watchlist == nil {
		return
	}
	entry := index["watchlist"]
	if s.now().Before(parseISO(entry.RetryAt)) {
		return
	}
	if at := parseISO(entry.CheckedAt); !at.IsZero() && s.now().Sub(at) < 12*time.Hour {
		return
	}
	rows, err := s.watchlist(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		entry.RetryAt = iso(s.now().Add(10 * time.Minute))
		slog.Warn("ohlcv_watchlist_failed", "error", err)
	} else {
		entry.CheckedAt = iso(s.now())
		entry.RetryAt = ""
		entry.Watchlist = [][2]string{}
		seen := map[[2]string]bool{}
		for _, row := range rows[:min(len(rows), maxOwnerWatchlist)] {
			if !seen[row] && (watchlistDaily(row) || watchlistFuture(row)) {
				seen[row] = true
				entry.Watchlist = append(entry.Watchlist, row)
			}
		}
		roots := watchlistRoots(entry)
		entry.VerifiedRoots = slices.DeleteFunc(entry.VerifiedRoots, func(root string) bool { return !slices.Contains(roots, root) })
		for id := range index {
			if strings.HasPrefix(id, "probe:") && !slices.Contains(roots, strings.TrimPrefix(id, "probe:")) {
				delete(index, id)
			}
		}
	}
	index["watchlist"] = entry
}

func watchlistRoots(entry seriesEntry) []string {
	roots := []string{}
	for _, row := range entry.Watchlist[:min(len(entry.Watchlist), maxOwnerWatchlist)] {
		root := row[1] + ":" + row[0]
		if watchlistFuture(row) && !slices.Contains(futuresSeries, root) && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

func (s *Service) reportSeriesCap(index ohlcvIndex) {
	count := (len(futuresSeries) + len(watchlistRoots(index["watchlist"]))) * len(storedTimeframes)
	entry := index["universe"]
	capped := count > maxScheduledSeries
	if capped && !entry.Capped {
		slog.Warn("ohlcv_universe_capped", "kind", "series", "count", count)
	}
	entry.Capped = capped
	index["universe"] = entry
}

func (s *Service) probeWatchlistRoots(ctx context.Context, index ohlcvIndex) {
	entry := index["watchlist"]
	roots := watchlistRoots(entry)
	roots = roots[:min(len(roots), maxScheduledSeries/len(storedTimeframes)-len(futuresSeries))]
	slices.SortStableFunc(roots, func(a, b string) int {
		an, bn := index["probe:"+a].Negative, index["probe:"+b].Negative
		if an == bn {
			return 0
		}
		if an {
			return 1
		}
		return -1
	})
	for _, root := range roots {
		if slices.Contains(entry.VerifiedRoots, root) {
			continue
		}
		key := "probe:" + root
		probe := index[key]
		if s.now().Before(parseISO(probe.RetryAt)) {
			continue
		}
		if !s.requestFits(ctx, 0, feedCallBudget) {
			return
		}
		parts := strings.Split(root, ":")
		_, err := s.loadBars(ctx, barInput{parts[1], parts[0], "5m", 5})
		if ctx.Err() != nil || errors.Is(err, errOHLCVBudget) {
			return
		}
		if err != nil {
			if errors.Is(err, core.ErrCacheBusy) || errors.Is(err, core.ErrSourceCooldown) {
				return
			}
			probe.Fails++
			probe.Negative = errors.Is(err, errNoBars)
			probe.RetryAt = iso(s.now().Add(time.Hour))
			index[key] = probe
		} else {
			entry.VerifiedRoots = append(entry.VerifiedRoots, root)
			index["watchlist"] = entry
			index[key] = seriesEntry{At: iso(s.now())}
		}
	}
}
