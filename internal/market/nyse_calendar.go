package market

import (
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// NYSE Holidays & Trading Hours: https://www.nyse.com/trade/hours-calendars
// shortcut: this published-date table ends in 2027; extend it before then.
var nyseClosed = map[string]bool{
	"2026-01-01": true, "2026-01-19": true, "2026-02-16": true,
	"2026-04-03": true, "2026-05-25": true, "2026-06-19": true,
	"2026-07-03": true, "2026-09-07": true, "2026-11-26": true,
	"2026-12-25": true,
	"2027-01-01": true, "2027-01-18": true, "2027-02-15": true,
	"2027-03-26": true, "2027-05-31": true, "2027-06-18": true,
	"2027-07-05": true, "2027-09-06": true, "2027-11-25": true,
	"2027-12-24": true,
}

var nyseEarlyClose = map[string]bool{
	"2026-11-27": true, "2026-12-24": true,
	"2027-11-26": true,
}

var nyseCalendarExpiredWarning sync.Once

// nyseCloseMinute returns zero on closed dates, otherwise the core-session close in ET minutes.
func nyseCloseMinute(local time.Time) int {
	date := local.Format("2006-01-02")
	_, lastYear := EquityCalendarYears()
	if local.Year() > lastYear {
		nyseCalendarExpiredWarning.Do(func() {
			slog.Warn("nyse_calendar_expired", "last_date", fmt.Sprintf("%04d-12-31", lastYear), "requested_date", date)
		})
	}
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || nyseClosed[date] {
		return 0
	}
	if nyseEarlyClose[date] {
		return 13 * 60
	}
	return 16 * 60
}

// EquityClose returns the regular-session close in New York, or false on a closed day.
func EquityClose(day time.Time) (time.Time, bool) {
	if marketLocation == nil {
		return time.Time{}, false
	}
	local := day.In(marketLocation)
	minute := nyseCloseMinute(local)
	first, last := EquityCalendarYears()
	if minute == 0 || local.Year() < first || local.Year() > last {
		return time.Time{}, false
	}
	return time.Date(local.Year(), local.Month(), local.Day(), minute/60, minute%60, 0, 0, local.Location()), true
}

// EquityCalendarYears is the inclusive year range covered by the reviewed NYSE calendar.
func EquityCalendarYears() (int, int) { return 2026, 2027 }
