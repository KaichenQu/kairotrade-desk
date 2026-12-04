package market

import (
	"context"
	"kairotrade/internal/core"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOfficialCalendarMergeDedupeAndEasternDST(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	dynamic := []any{
		M{"id": "fixture-GDP初值", "name": "GDP初值", "nameEn": "Advance GDP q/q", "source": "ForexFactory", "time": "2026-10-29T13:00:00Z", "forecast": "2.1%", "previous": "3%"},
		M{"id": "fixture-Other", "name": "Other", "source": "ForexFactory", "time": "2026-10-30T12:30:00Z"},
		M{"id": "fixture-Past", "name": "Past", "time": "2026-10-23T12:30:00Z"}, M{"id": "fixture-Later", "name": "Later", "time": "2026-11-10T12:30:00Z"},
	}
	events := mergeCalendarEvents(dynamic, now, now.Add(14*24*time.Hour), true)
	if len(events) != 5 {
		t.Fatal(events)
	}
	found := false
	for _, raw := range events {
		event := obj(raw)
		if event["name"] == "GDP初值" {
			found = true
			if event["source"] != "BEA" || event["time"] != "2026-10-29T12:30:00Z" || event["forecast"] != "2.1%" || event["previous"] != "3%" || event["stale"] != false || event["forecastStale"] != true {
				t.Fatal(event)
			}
		}
	}
	if !found {
		t.Fatal("official GDP absent")
	}
	winter := mergeCalendarEvents(nil, time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC), false)
	if len(winter) != 2 || obj(winter[0])["time"] != "2026-11-06T13:30:00Z" {
		t.Fatal(winter)
	}
}

func TestCalendarStaticOnlyWithoutRedisOrWeeklyFeeds(t *testing.T) {
	for _, cache := range []*core.Cache{nil, core.NewCache("")} {
		if cache != nil {
			defer cache.Close()
		}
		s := New(&core.App{Cache: cache, Client: &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) { t.Fatal("static read called upstream"); return nil, nil })}})
		s.now = func() time.Time { return time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC) }
		status, body := callOfficial(t, s.Calendar, "/api/calendar?days=14")
		if status != 200 || body["status"] != "ready" || body["stale"] != false || len(arr(body["events"])) != 4 || body["code"] != nil || len(arr(body["warnings"])) == 0 {
			t.Fatal(status, body)
		}
		evidence, err := s.ResearchEvidence(core.WithLanguage(context.Background(), core.Chinese), "calendar", "")
		if err != nil || len(arr(evidence["items"])) != 3 || !strings.Contains(str(obj(arr(evidence["items"])[0])["summary"]), "联储声明") || strings.Contains(str(obj(arr(evidence["items"])[0])["summary"]), "FOMC") {
			t.Fatal(evidence, err)
		}
	}
}

func TestOfficialCalendarRowsMatchReviewedSchedule(t *testing.T) {
	if len(officialCalendar.Events) != 10 || len(officialCalendar.Sources) != 3 || parseISO(officialCalendar.FetchedAt).IsZero() {
		t.Fatal(officialCalendar)
	}
	for _, row := range officialCalendar.Events {
		if row.Date < "2026-10-24" || row.Date > "2026-12-31" || row.Name == "" || row.NameEn == "" || row.Impact != "high" {
			t.Fatal(row)
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", row.Date+" "+row.TimeET, calendarNewYork)
		if err != nil || at.IsZero() {
			t.Fatal(row, err)
		}
		sourceFound := false
		for _, source := range officialCalendar.Sources[row.Source] {
			sourceFound = sourceFound || source == row.URL
		}
		if !sourceFound {
			t.Fatal(row)
		}
	}
}

func TestCalendarOfficialTimeWinsBeforeWindowFilter(t *testing.T) {
	dynamic := []any{M{"id": "fixture-GDP初值", "name": "GDP初值", "source": "ForexFactory", "time": "2026-10-29T13:00:00Z", "forecast": "2.1%", "previous": "3%"}}
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	events := mergeCalendarEvents(dynamic, now, now.Add(45*time.Minute), false)
	found := false
	for _, raw := range events {
		event := obj(raw)
		if event["name"] == "GDP初值" {
			found = true
			if event["forecast"] != "2.1%" || event["time"] != "2026-10-29T12:30:00Z" {
				t.Fatal(event)
			}
		}
	}
	if !found {
		t.Fatal("official event lost forecast outside dynamic window", events)
	}
	events = mergeCalendarEvents(dynamic, now.Add(45*time.Minute), now.Add(2*time.Hour), false)
	for _, raw := range events {
		if obj(raw)["name"] == "GDP初值" {
			t.Fatal("past official event retained incorrect future provider time", events)
		}
	}
}

func TestCalendarVariantsWithoutOfficialRowRemainDistinct(t *testing.T) {
	for _, title := range []string{"CPI", "Core CPI", "Core PCE Price Index", "PPI", "Core PPI", "Retail Sales"} {
		t.Run(title, func(t *testing.T) {
			rows := []calendarRow{}
			for _, suffix := range []string{" m/m", " y/y", " q/q"} {
				rows = append(rows, calendarRow{Title: title + suffix, Country: "USD", Date: "2026-11-11T08:30:00-05:00", Impact: "High", Forecast: suffix, Previous: "old"})
			}
			dynamic := normalizeCalendar(append(rows, rows[0]))
			dynamic = append(dynamic, dynamic[0])
			now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
			events := mergeCalendarEvents(dynamic, now, now.Add(24*time.Hour), true)
			if len(events) != 3 {
				t.Fatal(events)
			}
			for _, event := range events {
				if obj(event)["source"] != "ForexFactory" || obj(event)["stale"] != true {
					t.Fatal(event)
				}
			}
		})
	}
}

func TestCalendarOfficialRowAbsorbsAllVariantsWithHeadlineForecast(t *testing.T) {
	for _, tc := range []struct{ title, date, suffix string }{
		{"CPI", "2026-11-10", " m/m"},
		{"PCE Price Index", "2026-11-25", " m/m"},
		{"Advance GDP", "2026-10-29", " q/q"},
		{"Non-Farm Employment Change", "2026-11-06", ""},
	} {
		t.Run(tc.title, func(t *testing.T) {
			rows := []calendarRow{}
			for _, suffix := range []string{" y/y", "", " q/q", " m/m"} {
				rows = append(rows, calendarRow{Title: tc.title + suffix, Country: "USD", Date: tc.date + "T13:30:00Z", Impact: "High", Forecast: suffix + "forecast", Previous: suffix + "previous"})
			}
			dynamic := normalizeCalendar(rows)
			now, _ := time.Parse("2006-01-02", tc.date)
			for _, stale := range []bool{false, true} {
				for range 2 {
					events := mergeCalendarEvents(dynamic, now, now.Add(24*time.Hour), stale)
					count := 0
					for _, raw := range events {
						event := obj(raw)
						if event["name"] != calendarName(tc.title) {
							continue
						}
						count++
						if event["source"] == "ForexFactory" || event["forecast"] != tc.suffix+"forecast" || event["previous"] != tc.suffix+"previous" || event["forecastNameEn"] != tc.title+tc.suffix || event["stale"] != false || (event["forecastStale"] == true) != stale {
							t.Fatal(event)
						}
					}
					if count != 1 {
						t.Fatal(events)
					}
					for i, j := 0, len(dynamic)-1; i < j; i, j = i+1, j-1 {
						dynamic[i], dynamic[j] = dynamic[j], dynamic[i]
					}
				}
			}
		})
	}
}
