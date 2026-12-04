package market

import (
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
	"net/http"
	"strings"
	"testing"
	"time"
)

func calendarFixture() []calendarRow {
	return []calendarRow{
		{Title: "Core CPI m/m", Country: "USD", Date: "2026-10-18T08:30:00-04:00", Impact: "High", Forecast: "0.3%", Previous: "0.2%"},
		{Title: "Retail Sales m/m", Country: "USD", Date: "2026-10-17T08:30:00-04:00", Impact: "Medium"},
		{Title: "Old", Country: "USD", Date: "2026-10-16T08:30:00-04:00", Impact: "High"},
		{Title: "Outside week", Country: "USD", Date: "2026-10-25T08:30:00-04:00", Impact: "High"},
		{Title: "EUR", Country: "EUR", Date: "2026-10-18T08:30:00-04:00", Impact: "High"},
		{Title: "Low", Country: "USD", Date: "2026-10-18T08:30:00-04:00", Impact: "Low"},
		{Title: "Holiday", Country: "USD", Date: "2026-10-18T08:30:00-04:00", Impact: "Holiday"},
		{Title: "Bad time", Country: "USD", Date: "pending", Impact: "High"},
	}
}

func TestCalendarSharedWeeklyFetchAndReadTimeFiltering(t *testing.T) {
	calls := 0
	redis := miniredis.RunT(t)
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "nfs.faireconomy.media" {
			t.Error(r.URL)
		}
		return jsonResponse(calendarFixture()), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	status, v := callOfficial(t, a.Calendar, "/api/calendar")
	if status != 200 || v["status"] != "ready" || calls != 0 {
		t.Fatal(status, v, calls)
	}
	for _, s := range []*Service{a, b} {
		s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindCalendar), "us")
	}
	status, v = callOfficial(t, b.Calendar, "/api/calendar?lang=zh&days=14")
	events := arr(v["events"])
	if status != 200 || calls != 2 || len(events) != 6 || v["stale"] != false || obj(v["source"])["includesUnofficial"] != true || v["updatedAt"] == nil {
		t.Fatal(status, v, calls)
	}
	event := obj(events[1])
	if event["time"] != "2026-10-18T12:30:00Z" || event["name"] != "核心CPI" || event["forecast"] != "0.3%" || event["unofficial"] != true || event["source"] != nil {
		t.Fatal(event)
	}
	_, v = callOfficial(t, b.Calendar, "/api/calendar?lang=zh&days=1")
	if len(arr(v["events"])) != 1 {
		t.Fatal(v)
	}
	evidence, err := b.ResearchEvidence(context.Background(), "calendar", "")
	if err != nil || len(arr(evidence["items"])) != 1 || !strings.Contains(str(obj(arr(evidence["items"])[0])["summary"]), "2026-10-18 20:30") {
		t.Fatal(evidence, err)
	}
	b.now = func() time.Time { return a.now().Add(25 * time.Hour) }
	_, v = callOfficial(t, b.Calendar, "/api/calendar")
	if len(arr(v["events"])) != 4 || v["stale"] != true {
		t.Fatal(v)
	}
}

func TestCalendarNamesAndInvalidRows(t *testing.T) {
	for title, want := range map[string]string{"CPI y/y": "消费者物价指数", "Prelim GDP q/q": "GDP修正值", "Fed Chair Powell Speaks": "联储主席讲话", "Unknown release": "Unknown release"} {
		if calendarName(title) != want {
			t.Fatal(title)
		}
	}
	rows := calendarFixture()[:1]
	rows = append(rows, calendarRow{Country: "USD", Title: strings.Repeat("x", 241), Date: rows[0].Date, Impact: "High"})
	rows = append(rows, rows[0])
	if len(normalizeCalendar(rows)) != 1 {
		t.Fatal(normalizeCalendar(rows))
	}
}

func TestCalendarUnavailableAndPartialCoverage(t *testing.T) {
	for _, mode := range []string{"partial", "offline", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			s := officialFixture(t, miniredis.RunT(t), func(r *http.Request) (*http.Response, error) {
				calls++
				if mode == "oversized" {
					return jsonResponse(make([]calendarRow, 1001)), nil
				}
				if mode == "partial" && strings.Contains(r.URL.Path, "thisweek") {
					return jsonResponse(calendarFixture()), nil
				}
				return nil, errors.New("offline")
			})
			v, err := s.fetchCalendar(context.Background())
			if calls != 2 {
				t.Fatal(calls)
			}
			if mode == "partial" {
				if err != nil || v["status"] != "partial" || len(v["warnings"].([]string)) != 1 {
					t.Fatal(v, err)
				}
			} else if err == nil {
				t.Fatal("failure accepted", v)
			}
		})
	}
}

func TestCalendarInputAndMissingSharedCache(t *testing.T) {
	s := New(&core.App{Cache: core.NewCache("")})
	s.now = func() time.Time { return time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC) }
	defer s.app.Cache.Close()
	for _, query := range []string{"0", "15", "-1", "x", "1.5", "", "1&days=2"} {
		status, _ := callOfficial(t, s.Calendar, "/api/calendar?lang=zh&days="+query)
		if status != 400 {
			t.Fatal(query, status)
		}
	}
	status, v := callOfficial(t, s.Calendar, "/api/calendar")
	if status != 503 || v["code"] != "SHARED_CACHE_REQUIRED" {
		t.Fatal(status, v)
	}
	s.app.Cache = nil
	status, _ = callOfficial(t, s.Calendar, "/api/calendar")
	if status != 503 {
		t.Fatal(status)
	}
}
