package market

import (
	"strings"
	"time"
)

// Intraday age follows the venue's trading session. Weekly and monthly bars keep their own periods.
func observationStale(symbol string, observed, now time.Time, interval string) bool {
	if observed.IsZero() || observed.After(now.Add(time.Minute)) {
		return false
	}
	future, equity := observationVenue(symbol)
	if future {
		return globexOpen(now) && observationTooOld(observed, now, interval)
	}
	if !equity {
		return false
	}
	if interval == "1w" || interval == "1M" {
		return observationTooOld(observed, now, interval)
	}
	if !usEquityOpen(now) {
		return dailyStale(now, iso(observed))
	}
	local := now.In(marketLocation)
	if local.Hour() == 9 {
		return dailyStale(now, iso(observed)) // the opening fetch may lag, but an older session is still stale
	}
	return observationTooOld(observed, now, interval)
}

// Twelve-hour lanes can keep a session current without meeting an intraday age threshold.
func sessionStale(symbol string, observed, now time.Time) bool {
	if observed.IsZero() || observed.After(now.Add(time.Minute)) {
		return false
	}
	future, equity := observationVenue(symbol)
	if future {
		// Sunday's first quote slot is 00:00 UTC after Globex reopens (19:00 EST / 20:00 EDT).
		waitingForSundaySlot := marketLocation != nil && now.In(marketLocation).Weekday() == time.Sunday && now.UTC().Weekday() == time.Sunday
		return !waitingForSundaySlot && globexOpen(now) && now.Sub(observed) > 24*time.Hour
	}
	return equity && dailyStale(now, iso(observed))
}

func observationVenue(symbol string) (future, equity bool) {
	exchange, instrument, qualified := strings.Cut(symbol, ":")
	if strings.HasSuffix(symbol, "=F") || qualified && watchlistFuture([2]string{instrument, exchange}) {
		return true, false
	}
	if !qualified {
		instrument = symbol
	}
	if strings.Contains(instrument, ".") && !yahooClassRE.MatchString(instrument) || qualified && !usListedExchanges[exchange] && exchange != "US" {
		return false, false
	}
	return false, true
}

// bars canonicalizes intervals before this call; quotes and sparks use 5m.
func observationTooOld(observed, now time.Time, interval string) bool {
	switch interval {
	case "1w":
		return observed.Before(now.AddDate(0, 0, -14))
	case "1M":
		return observed.Before(now.AddDate(0, -2, 0))
	}
	period := 24 * time.Hour
	if interval != "1d" {
		period, _ = time.ParseDuration(interval)
	}
	return now.Sub(observed) > max(2*period, 30*time.Minute)
}

func usEquityOpen(now time.Time) bool {
	if marketLocation == nil {
		return false
	}
	local := now.In(marketLocation)
	minutes := local.Hour()*60 + local.Minute()
	closeMinute := nyseCloseMinute(local)
	return minutes >= 9*60+30 && minutes < closeMinute
}

func observedSparkStale(symbol string, series M, now time.Time) bool {
	times := arr(series["timestamp"])
	closes := arr(series["close"])
	for i := min(len(times), len(closes)) - 1; i >= 0; i-- {
		stamp, timeOK := number(times[i])
		close, closeOK := number(closes[i])
		if timeOK && closeOK && close > 0 && stamp > 0 && stamp <= 8.64e12 {
			return observationStale(symbol, time.Unix(int64(stamp), 0), now, "5m")
		}
	}
	return false // no verified observation; the snapshot's fetch slot still governs its stale flag
}
