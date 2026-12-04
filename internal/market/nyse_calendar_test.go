package market

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNYSEPublishedDates(t *testing.T) {
	closed := []string{
		"2026-01-01", "2026-01-19", "2026-02-16", "2026-04-03", "2026-05-25",
		"2026-06-19", "2026-07-03", "2026-09-07", "2026-11-26", "2026-12-25",
		"2027-01-01", "2027-01-18", "2027-02-15", "2027-03-26", "2027-05-31",
		"2027-06-18", "2027-07-05", "2027-09-06", "2027-11-25", "2027-12-24",
	}
	if len(nyseClosed) != len(closed) {
		t.Fatalf("NYSE closed-date count = %d, want %d", len(nyseClosed), len(closed))
	}
	for _, date := range closed {
		at := parseISO(date + "T12:00:00-05:00").In(marketLocation)
		if !nyseClosed[date] || nyseCloseMinute(at) != 0 {
			t.Errorf("%s should be closed", date)
		}
	}
	early := []string{"2026-11-27", "2026-12-24", "2027-11-26"}
	if len(nyseEarlyClose) != len(early) {
		t.Fatalf("NYSE early-close count = %d, want %d", len(nyseEarlyClose), len(early))
	}
	for _, date := range early {
		at := parseISO(date + "T12:00:00-05:00").In(marketLocation)
		if !nyseEarlyClose[date] || nyseCloseMinute(at) != 13*60 {
			t.Errorf("%s should close at 13:00 ET", date)
		}
	}
}

func TestNYSECalendarExpiryWarnsOnce(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	nyseCalendarExpiredWarning = sync.Once{}
	at := parseISO("2028-01-03T08:00:00-05:00")
	usEquityOpen(at)
	nyseCloseMinute(at.AddDate(0, 0, 1).In(marketLocation))
	if got := strings.Count(logs.String(), "nyse_calendar_expired"); got != 1 {
		t.Fatalf("expiry warning count = %d, want 1: %s", got, logs.String())
	}
}

func TestNYSEEquitySessionHours(t *testing.T) {
	for _, tc := range []struct {
		at   string
		open bool
	}{
		{"2026-11-25T11:00:00-05:00", true},
		{"2026-11-26T11:00:00-05:00", false},
		{"2026-11-27T12:59:00-05:00", true},
		{"2026-11-27T13:00:00-05:00", false},
		{"2026-12-24T12:59:00-05:00", true},
		{"2026-12-24T13:00:00-05:00", false},
		{"2026-12-25T11:00:00-05:00", false},
		{"2027-11-25T11:00:00-05:00", false},
		{"2027-11-26T13:00:00-05:00", false},
	} {
		at, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := usEquityOpen(at); got != tc.open {
			t.Errorf("%s: open=%v, want %v", tc.at, got, tc.open)
		}
	}
}

func TestNYSEHolidayDoesNotAgeDailyBars(t *testing.T) {
	now := parseISO("2026-11-26T20:30:00-05:00")
	if dailyStale(now, "2026-11-25T16:00:00-05:00") {
		t.Fatal("Thanksgiving must not require a new daily bar")
	}
	if dailyStale(parseISO("2026-11-27T18:59:00-05:00"), "2026-11-25T16:00:00-05:00") {
		t.Fatal("Black Friday morning quote remains current before the evening pass")
	}
	if !dailyStale(parseISO("2026-11-27T20:30:00-05:00"), "2026-11-25T16:00:00-05:00") {
		t.Fatal("Black Friday daily bar is due at the evening pass")
	}
}

func TestEarlyCloseMorningQuotesStayFreshUntilEveningPass(t *testing.T) {
	for _, tc := range []struct{ session, prior string }{
		{"2026-11-27", "2026-11-25"},
		{"2026-12-24", "2026-12-23"},
	} {
		t.Run(tc.session, func(t *testing.T) {
			s, mux := newFallbackFixture(t)
			at := parseISO(tc.session + "T18:59:00-05:00")
			s.now = func() time.Time { return at }
			fetched := parseISO(tc.session + "T07:05:00-05:00")
			quote := M{"price": 100, "prevClose": 99, "asOf": tc.prior + "T16:00:00-05:00", "fetchedAt": iso(fetched), "slot": publicSlot(fetched)}
			if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "XLU"), quote, time.Hour); err != nil {
				t.Fatal(err)
			}
			_, values := request(t, mux, "/api/quotes?symbols=XLU")
			if got := obj(obj(values["quotes"])["XLU"])["stale"]; got != false {
				t.Fatal("morning quote marked stale before 20:30 ET", got, values)
			}
		})
	}
}

// Goes red from 1 January of the table's last year, a full year before the scheduler runs out of sessions.
func TestNYSECalendarCoversNextYear(t *testing.T) {
	_, last := EquityCalendarYears()
	if want := time.Now().Year() + 1; last < want {
		t.Fatalf("NYSE calendar ends in %d; add the published %d holidays and early closes from https://www.nyse.com/trade/hours-calendars", last, want)
	}
	for date := range nyseClosed {
		if strings.HasPrefix(date, fmt.Sprintf("%04d-", last)) {
			return
		}
	}
	t.Fatalf("EquityCalendarYears ends in %d but nyseClosed has no %d dates", last, last)
}

func TestEquityCloseWarnsOncePastTheTable(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	nyseCalendarExpiredWarning = sync.Once{}
	_, last := EquityCalendarYears()
	day := time.Date(last+1, time.January, 4, 12, 0, 0, 0, marketLocation)
	for i := range 5 {
		if _, ok := EquityClose(day.AddDate(0, 0, i)); ok {
			t.Fatal("EquityClose answered for a day past the table", day.AddDate(0, 0, i))
		}
	}
	if got := strings.Count(logs.String(), "nyse_calendar_expired"); got != 1 {
		t.Fatalf("expiry warning count = %d, want 1: %s", got, logs.String())
	}
}
