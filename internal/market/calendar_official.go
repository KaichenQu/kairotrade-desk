package market

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"kairotrade/knowledge"
)

type officialCalendarRow struct {
	Name   string `json:"name"`
	NameEn string `json:"nameEn"`
	Source string `json:"source"`
	Date   string `json:"date"`
	TimeET string `json:"timeET"`
	Impact string `json:"impact"`
	URL    string `json:"url"`
}

var calendarNewYork = func() *time.Location {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return location
}()

var officialCalendar = func() struct {
	FetchedAt string                `json:"fetchedAt"`
	Sources   map[string][]string   `json:"sources"`
	Events    []officialCalendarRow `json:"events"`
} {
	var schedule struct {
		FetchedAt string                `json:"fetchedAt"`
		Sources   map[string][]string   `json:"sources"`
		Events    []officialCalendarRow `json:"events"`
	}
	// This reviewed file ships in the binary; malformed tracked data fails tests.
	data, err := knowledge.CalendarFiles.ReadFile("calendar/us-2026.json")
	if err != nil {
		panic(err)
	}
	if err = json.Unmarshal(data, &schedule); err != nil {
		panic(err)
	}
	return schedule
}()

func mergeCalendarEvents(dynamic []any, now, end time.Time, stale bool) []any {
	byEvent := map[string]M{}
	variants := map[string][]M{}
	key := func(event M, at time.Time) string {
		return at.In(calendarNewYork).Format("2006-01-02") + ":" + str(event["name"])
	}
	for _, raw := range dynamic {
		event := obj(raw)
		at, err := time.Parse(time.RFC3339, str(event["time"]))
		if err != nil {
			continue
		}
		copy := M{}
		for k, v := range event {
			copy[k] = v
		}
		copy["stale"] = stale
		id := str(copy["id"])
		if byEvent[id] == nil {
			byEvent[id] = copy
			variants[key(copy, at)] = append(variants[key(copy, at)], copy)
		}
	}
	for _, row := range officialCalendar.Events {
		at, err := time.ParseInLocation("2006-01-02 15:04", row.Date+" "+row.TimeET, calendarNewYork)
		if err != nil {
			continue
		}
		hash := sha256.Sum256([]byte("official:" + row.Source + ":" + row.Date + ":" + row.Name))
		event := M{"id": hex.EncodeToString(hash[:12]), "name": row.Name, "nameEn": row.NameEn, "source": row.Source, "time": at.UTC().Format(time.RFC3339), "impact": row.Impact, "url": row.URL, "forecast": "", "previous": "", "stale": false}
		id := key(event, at)
		matches := variants[id]
		if len(matches) > 0 {
			// Headline changes are m/m, except GDP (q/q); ties are deterministic.
			const cpiName, pceName, gdpName = "消费者物价指数", "PCE物价指数", "GDP初值"
			preferred := ""
			switch row.Name {
			case cpiName, pceName:
				preferred = " m/m"
			case gdpName:
				preferred = " q/q"
			}
			rank := func(event M) int {
				title := str(event["nameEn"])
				if preferred != "" && strings.HasSuffix(title, preferred) {
					return 0
				}
				if !strings.HasSuffix(title, " m/m") && !strings.HasSuffix(title, " y/y") && !strings.HasSuffix(title, " q/q") {
					return 1
				}
				return 2
			}
			sort.Slice(matches, func(i, j int) bool {
				if rank(matches[i]) != rank(matches[j]) {
					return rank(matches[i]) < rank(matches[j])
				}
				return str(matches[i]["id"]) < str(matches[j]["id"])
			})
			previous := matches[0]
			event["forecast"], event["previous"] = previous["forecast"], previous["previous"]
			event["forecastNameEn"] = previous["nameEn"]
			for _, dynamic := range matches {
				delete(byEvent, str(dynamic["id"]))
			}
			if stale && (str(event["forecast"]) != "" || str(event["previous"]) != "") {
				event["forecastStale"] = true
			}
		}
		byEvent[str(event["id"])] = event
	}
	events := make([]any, 0, len(byEvent))
	for _, event := range byEvent {
		at, _ := time.Parse(time.RFC3339, str(event["time"]))
		if !at.Before(now) && at.Before(end) {
			events = append(events, event)
		}
	}
	sortCalendarEvents(events)
	return events
}
