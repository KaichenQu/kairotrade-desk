package market

import (
	"context"
	"crypto/sha256"
	"fmt"
	"kairotrade/internal/core"
	"kairotrade/internal/priceaction"
	"net/http"
	"time"
)

// Bump structuresVersion whenever the detector's rules or the answer's fields change, so a deploy never serves an answer
// computed by old rules or missing a field the client reads (v3: recheckAt, which a v2 answer cached before it lacks;
// v4: measured moves as a share of price on both sides, a moved entry that follows its line, the zero bound and the
// reward, risk and reach bounds; v5: ended structures within 60 bars, field ended, and the three-push tint polygon, field fill;
// v6: a three push's pushes, field legs, which the client draws as arrows; v7: a three push's first push starting from
// a swing beyond the swing after it and three to five pushes, triangles that coil and measure from their highest high to
// their lowest low, field limit with no second quote after a limit entry filled, doubles across minor swings, and a flag
// channel's breakout plan).
const structuresVersion = "v7"

// structureBars is /api/bars' default count (200), fewer than the desk's 300: a store that answers /api/bars' default
// read answers this one too, with no long-history registration and no pending answer of its own, and the detector reads
// the newest 200 of the bars the desk draws.
const structureBars = defaultBarCount

// detectStructures is the detector; tests count its calls.
var detectStructures = priceaction.Detect

// barEnd is when a bar that opened at start ends. Two venues are session-aware: a US equity bar ends with its session
// on the NYSE calendar (early closes included), and a CME futures bar with its Globex trade date (17:00 New York; a
// holiday has none, so the session opened for it ends with the next trade date). For 1d that is the day's close, for
// 1w and 1M the last session of the week or month, and an equity intraday bar ends at the latest with that day's
// close. A future's week or month ends with the last weekday Globex may trade (globexMayTrade). Bars of every other
// venue, and equity dates past the calendar, run their plain span: a day, a week, a month.
func barEnd(start time.Time, interval, instrument string) time.Time {
	end := start.Add(timeframeDuration(interval))
	switch interval {
	case "1w":
		end = start.AddDate(0, 0, 7)
	case "1M":
		end = start.AddDate(0, 1, 0)
	}
	future, equity := observationVenue(instrument)
	if !future && !equity || marketLocation == nil {
		return end
	}
	if !calendarBar(interval) {
		if close, ok := EquityClose(start); equity && ok && start.Before(close) && end.After(close) {
			return close
		}
		return end
	}
	sessionClose := EquityClose
	if future {
		sessionClose = globexClose
		if interval != "1d" {
			sessionClose = globexMayTrade
		}
	}
	first := barDate(start)
	if future && interval == "1d" {
		// A holiday has no trade date: the session that opened for it trades on into the next trade date's close.
		for day := first; day.Before(first.AddDate(0, 0, 5)); day = day.AddDate(0, 0, 1) {
			if close, ok := sessionClose(day); ok {
				return close
			}
		}
		return end
	}
	last := first
	switch interval {
	case "1w":
		// The Sunday closing the bar's own Monday-to-Sunday week, so a week stamped on its Tuesday stays in that week.
		last = first.AddDate(0, 0, (7-int(first.Weekday()))%7)
	case "1M":
		last = time.Date(first.Year(), first.Month()+1, 0, 12, 0, 0, 0, marketLocation)
	}
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		if close, ok := sessionClose(day); ok {
			return close
		}
	}
	return end
}

// globexMayTrade is 17:00 New York on a weekday CME may trade, which ends a future's week or month. CME trades a short
// session on most NYSE holidays and, some years, on Good Friday (2026: MES had a Friday 04-03 trade date), so a week
// ends Friday at 17:00 whenever that Friday may trade, and only Christmas and New Year's Day, when Globex stays shut, end
// it sooner. The rule errs late, never early: a period counted open a day too long costs one wait, one counted closed
// before its last trade serves an unfinished bar.
func globexMayTrade(day time.Time) (time.Time, bool) {
	local := day.In(marketLocation)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || local.Month() == time.December && local.Day() == 25 || local.Month() == time.January && local.Day() == 1 {
		return time.Time{}, false
	}
	return time.Date(local.Year(), local.Month(), local.Day(), 17, 0, 0, 0, marketLocation), true
}

// recheckAt is when a client should ask again: the end of the bar after the one that opened at last, the earliest time
// a newer closed bar can exist. It reads only that last closed bar, the interval and the instrument, so every viewer of
// the same bars, and so of one cached answer, reads the same time. It errs early, never late: an early time costs a
// client one bar-length retry, a late one hides a closed bar. An intraday bar's successor opens at its end at the
// earliest (overnight that is early), and a venue without a session table runs its plain span.
func recheckAt(last time.Time, interval, instrument string) time.Time {
	future, equity := observationVenue(instrument)
	if !calendarBar(interval) || !future && !equity || marketLocation == nil {
		return barEnd(barEnd(last, interval, instrument), interval, instrument)
	}
	next := barDate(last)
	switch interval {
	case "1d":
		sessionClose := EquityClose
		if future {
			sessionClose = globexClose
		}
		next = next.AddDate(0, 0, 1)
		// The next day with a session; past the calendar, the plain next day.
		for day := next; day.Before(next.AddDate(0, 0, 14)); day = day.AddDate(0, 0, 1) {
			if _, ok := sessionClose(day); ok {
				next = day
				break
			}
		}
	case "1w":
		next = next.AddDate(0, 0, (7-int(next.Weekday()))%7+1)
	case "1M":
		next = time.Date(next.Year(), next.Month()+1, 1, 12, 0, 0, 0, marketLocation)
	}
	// 17:00 New York the evening before is the earliest stamp barDate reads as that date, so a plain span past the
	// calendar runs from it too.
	return barEnd(time.Date(next.Year(), next.Month(), next.Day()-1, 17, 0, 0, 0, marketLocation), interval, instrument)
}

// finalBy is the earliest read that holds a bar's final values. For a session-aware venue that is the bar's end. Any
// other venue's 1d, 1w or 1M bar runs its plain span, which ends at the next session's open, well after the venue's
// own close; waiting for a read past it would keep a finished bar out through the next session, so a read on a later
// UTC day than the span's last day counts.
func finalBy(end time.Time, interval, instrument string) time.Time {
	if future, equity := observationVenue(instrument); future || equity || !calendarBar(interval) {
		return end
	}
	return end.UTC().Truncate(24 * time.Hour)
}

// calendarBar reports a 1d, 1w or 1M bar, which spans sessions rather than a fixed duration.
func calendarBar(interval string) bool {
	return interval == "1d" || interval == "1w" || interval == "1M"
}

// barDate is the session date a 1d, 1w or 1M bar opened on, at noon New York so day steps stay clear of daylight-saving
// changes. Feeds stamp these bars at the session open or at New York or UTC midnight, and a UTC-midnight stamp reads as
// the evening before on the New York clock. No equity session opens after 17:00 New York and Globex's 18:00 open
// starts the next day's session, so a later stamp belongs to the next day.
func barDate(start time.Time) time.Time {
	local := start.In(marketLocation)
	day := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, marketLocation)
	if local.Hour() >= 17 {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// GET /api/price-action/structures computes from the server's own bars, the ones /api/bars serves, so one shared
// result can never carry bars a client made up. Only closed bars count, so the result changes once per bar, and every
// viewer of the same bars reads the same cached answer.
func (s *Service) structures(w http.ResponseWriter, r *http.Request) {
	in, ok := barQuery(w, r)
	if !ok {
		return
	}
	in.count = structureBars
	loaded, kicked := s.barsResult(r.Context(), in)
	if loaded == nil {
		s.barsPending(w, r, in, kicked)
		return
	}
	// A bar is closed once its session or span is over and the store read it after that; one read mid-formation is not
	// its final value. A result with no fetch time was read just now.
	now, instrument := s.now(), in.exchange+":"+in.symbol
	bars := arr(loaded["bars"])
	captured := parseISO(loaded["fetchedAt"])
	if captured.IsZero() {
		captured = now
	}
	// The daily store's write time moves on with a write that no longer carries its last bar, so it names when that
	// bar's values were read in readAt; asOf there is the last trade, which can print before the close.
	if read := parseISO(loaded["readAt"]); !read.IsZero() {
		captured = read
	}
	for len(bars) > 0 {
		end := barEnd(parseISO(obj(bars[len(bars)-1])["time"]), in.interval, instrument)
		if !end.After(now) && !captured.Before(finalBy(end, in.interval, instrument)) {
			break
		}
		bars = bars[:len(bars)-1]
	}
	if len(bars) == 0 {
		core.JSON(w, 200, M{"structures": []any{}, "plans": []any{}, "asOf": nil, "recheckAt": nil})
		return
	}
	last := parseISO(obj(bars[len(bars)-1])["time"])
	asOf, recheck := last.Unix(), recheckAt(last, in.interval, instrument).Unix()
	// The key names the exact bars computed: a viewer reading another store's bars, or a bar restated in place, gets
	// its own entry, never a result computed from bars it did not read.
	digest := sha256.New()
	for _, raw := range bars {
		bar := obj(raw)
		fmt.Fprintf(digest, "%v %v %v %v %v\n", bar["time"], bar["open"], bar["high"], bar["low"], bar["close"])
	}
	key := fmt.Sprintf("market:pa-structures:%s:%s:%s:%s:%x", structuresVersion, in.exchange, in.symbol, in.interval, digest.Sum(nil)[:16])
	cached := func(ctx context.Context) M {
		var value M
		// A cache error reads as a miss: the answer is computed and served all the same.
		if hit, err := s.store().Get(ctx, key, &value); err == nil && hit {
			return value
		}
		return nil
	}
	if value := cached(r.Context()); value != nil {
		core.JSON(w, 200, value)
		return
	}
	value, err, _ := s.structureFlights.Do(r.Context(), key, func() (M, error) {
		// The leader's cache work outlives its request: waiters and the next viewers read what it stores.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		// A request that missed just before the previous leader's write finds it here instead of computing again.
		if value := cached(ctx); value != nil {
			return value, nil
		}
		out, err := detectStructures(bars)
		if err != nil {
			return nil, err
		}
		out["asOf"], out["recheckAt"] = asOf, recheck
		// A few bars of this interval, at most a day; newer bars are a new key anyway.
		_ = s.store().Set(ctx, key, out, min(24*time.Hour, 3*timeframeDuration(in.interval)))
		return out, nil
	})
	// A viewer that went away gets no answer, and its cancelled wait is not a server failure.
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		core.LogFailure(s.app, r, "STRUCTURES_UNAVAILABLE", err, "instrument", instrument, "interval", in.interval)
		core.JSON(w, 502, M{"error": core.RequestLanguage(r).Text("形态暂时无法计算。", "Chart patterns are temporarily unavailable."), "code": "STRUCTURES_UNAVAILABLE"})
		return
	}
	core.JSON(w, 200, value)
}
