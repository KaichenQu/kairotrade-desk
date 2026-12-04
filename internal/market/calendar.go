package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const calendarURL = "https://www.forexfactory.com/calendar"

var calendarNames = map[string]core.Bilingual{
	"CPI":                            core.Copy("消费者物价指数", "CPI"),
	"Core CPI":                       core.Copy("核心CPI", "Core CPI"),
	"Non-Farm Employment Change":     core.Copy("非农就业", "Non-Farm Employment Change"),
	"Unemployment Rate":              core.Copy("失业率", "Unemployment Rate"),
	"FOMC Statement":                 core.Copy("联储声明", "FOMC Statement"),
	"FOMC Meeting Minutes":           core.Copy("联储会议纪要", "FOMC Meeting Minutes"),
	"Federal Funds Rate":             core.Copy("联邦基金利率", "Federal Funds Rate"),
	"Core PCE Price Index":           core.Copy("核心PCE", "Core PCE Price Index"),
	"PCE Price Index":                core.Copy("PCE物价指数", "PCE Price Index"),
	"Advance GDP":                    core.Copy("GDP初值", "Advance GDP"),
	"Prelim GDP":                     core.Copy("GDP修正值", "Prelim GDP"),
	"Final GDP":                      core.Copy("GDP终值", "Final GDP"),
	"Unemployment Claims":            core.Copy("初请失业金", "Unemployment Claims"),
	"ISM Manufacturing PMI":          core.Copy("ISM制造业PMI", "ISM Manufacturing PMI"),
	"ISM Services PMI":               core.Copy("ISM服务业PMI", "ISM Services PMI"),
	"Retail Sales":                   core.Copy("零售销售", "Retail Sales"),
	"Core Retail Sales":              core.Copy("核心零售销售", "Core Retail Sales"),
	"PPI":                            core.Copy("生产者物价指数", "PPI"),
	"Core PPI":                       core.Copy("核心生产者物价指数", "Core PPI"),
	"FOMC Press Conference":          core.Copy("联储新闻发布会", "FOMC Press Conference"),
	"ADP Non-Farm Employment Change": core.Copy("ADP非农就业", "ADP Non-Farm Employment Change"),
	"JOLTS Job Openings":             core.Copy("JOLTS职位空缺", "JOLTS Job Openings"),
}

type calendarRow struct {
	Title    string `json:"title"`
	Country  string `json:"country"`
	Date     string `json:"date"`
	Impact   string `json:"impact"`
	Forecast string `json:"forecast"`
	Previous string `json:"previous"`
}

func calendarName(title string) string {
	base := title
	for _, suffix := range []string{" m/m", " y/y", " q/q"} {
		base = strings.TrimSuffix(base, suffix)
	}
	if name, ok := calendarNames[base]; ok {
		return name.Text(core.Chinese)
	}
	if strings.HasPrefix(title, "Fed Chair ") && strings.HasSuffix(title, " Speaks") {
		return fedChairSpeech.Text(core.Chinese)
	}
	return title
}

var fedChairSpeech = core.Copy("联储主席讲话", "Fed Chair speaks")

func normalizeCalendar(raw []calendarRow) []any {
	events := []any{}
	seen := map[string]bool{}
	for _, row := range raw {
		if row.Country != "USD" || (row.Impact != "High" && row.Impact != "Medium") {
			continue
		}
		date, err := time.Parse(time.RFC3339, row.Date)
		if err != nil || date.Year() < 2000 || date.Year() > 2100 || strings.TrimSpace(row.Title) == "" || len(row.Title) > 240 || len(row.Forecast) > 80 || len(row.Previous) > 80 {
			continue
		}
		stamp := date.UTC().Format(time.RFC3339)
		hash := sha256.Sum256([]byte(row.Title + "\n" + stamp))
		id := hex.EncodeToString(hash[:12])
		if seen[id] {
			continue
		}
		seen[id] = true
		events = append(events, M{"id": id, "name": calendarName(row.Title), "nameEn": row.Title, "source": "ForexFactory", "time": stamp, "impact": strings.ToLower(row.Impact), "url": calendarURL, "forecast": row.Forecast, "previous": row.Previous})
	}
	sortCalendarEvents(events)
	return events
}

func sortCalendarEvents(events []any) {
	sort.Slice(events, func(i, j int) bool {
		a, b := obj(events[i]), obj(events[j])
		if a["time"] == b["time"] {
			return str(a["id"]) < str(b["id"])
		}
		return str(a["time"]) < str(b["time"])
	})
}

func (s *Service) fetchCalendar(ctx context.Context) (M, error) {
	// syncPublicItem gates each slot; official sources still require the shared cache.
	if s.app.Cache.Status()["configured"] != true {
		return nil, core.ErrCacheUnavailable
	}
	rows := []calendarRow{}
	warnings := []string{}
	loaded := 0
	for _, week := range []string{"thisweek", "nextweek"} {
		var raw []calendarRow
		err := s.officialJSON(ctx, http.MethodGet, "https://nfs.faireconomy.media/ff_calendar_"+week+".json", "KairoTrade/1.0", nil, 1<<20, &raw)
		if err != nil || len(raw) > 1000 {
			warnings = append(warnings, week)
			continue
		}
		loaded++
		rows = append(rows, raw...)
	}
	if loaded == 0 {
		return nil, errors.New("calendar source unavailable")
	}
	status := "ready"
	if len(warnings) > 0 {
		status = "partial"
	}
	return M{"status": status, "items": normalizeCalendar(rows), "asOf": iso(s.now()), "fetchedAt": iso(s.now()), "warnings": warnings}, nil
}

func (s *Service) Calendar(w http.ResponseWriter, r *http.Request) {
	days := 14
	if values, ok := r.URL.Query()["days"]; ok {
		var err error
		if len(values) != 1 {
			core.JSON(w, 400, M{"code": "INVALID_DAYS", "error": core.RequestLanguage(r).Text("日历天数需要在 1–14 之间。", "Choose a calendar range of 1 to 14 days.")})
			return
		}
		days, err = strconv.Atoi(values[0])
		if err != nil || days < 1 || days > 14 {
			core.JSON(w, 400, M{"code": "INVALID_DAYS", "error": core.RequestLanguage(r).Text("日历天数需要在 1–14 之间。", "Choose a calendar range of 1 to 14 days.")})
			return
		}
	}
	r = core.WithRequestLanguage(r, "")
	body, status := s.calendarData(r.Context(), days)
	lang := core.RequestLanguage(r)
	short := strings.NewReplacer(lang.Text("暂不可用，日历覆盖不完整。", " are unavailable, so calendar coverage is incomplete."), lang.Text("暂不可用。", " are unavailable."))
	if warnings, ok := body["warnings"].([]any); ok {
		for i, warning := range warnings {
			warnings[i] = short.Replace(str(warning))
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	if events, ok := body["events"]; ok {
		body["events"] = withoutRecordURLs(arr(events))
	}
	core.JSON(w, status, body)
}

// Read both current warning codes and the previous stored warning strings.
func calendarWarning(warning string, lang core.Language) string {
	const legacyCoverageSuffix = " 日程未取得，日历覆盖不完整。"
	week := strings.TrimSuffix(strings.TrimPrefix(warning, "ForexFactory "), legacyCoverageSuffix)
	switch week {
	case "thisweek":
		return lang.Text("本周部分日程暂不可用，日历覆盖不完整。", "Some events this week are unavailable, so calendar coverage is incomplete.")
	case "nextweek":
		return lang.Text("下周部分日程暂不可用，日历覆盖不完整。", "Some events next week are unavailable, so calendar coverage is incomplete.")
	default:
		return warning
	}
}

func (s *Service) calendarData(ctx context.Context, days int) (M, int) {
	lang := core.ContextLanguage(ctx)
	extra := M{"events": []any{}, "updatedAt": nil}
	var body M
	var status int
	if s.app.Cache == nil {
		body, status = s.officialBody(ctx, "calendar", core.CacheResult[M]{}, core.ErrCacheUnavailable, extra)
	} else if value := s.publicSnapshot(ctx, kindCalendar, "us"); value != nil {
		extra["events"], extra["updatedAt"] = arr(value["items"]), value["fetchedAt"]
		body, status = s.officialBody(ctx, "calendar", s.officialResult(value), nil, extra)
	} else {
		body, status = s.officialPending(ctx, "calendar", extra)
	}
	events := mergeCalendarEvents(arr(body["events"]), s.now(), s.now().Add(time.Duration(days)*24*time.Hour), body["stale"] == true)
	for _, raw := range events {
		event := obj(raw)
		event["name"] = lang.Text(str(event["name"]), str(event["nameEn"]))
		// Only the weekly feed is unofficial; the row says so itself, and the provider's name stays out of the response.
		event["unofficial"] = event["source"] == "ForexFactory"
		delete(event, "source")
	}
	body["events"] = events
	warnings := []any{}
	switch existing := body["warnings"].(type) {
	case []any:
		for _, warning := range existing {
			warnings = append(warnings, calendarWarning(str(warning), lang))
		}
	case []string:
		for _, warning := range existing {
			warnings = append(warnings, calendarWarning(warning, lang))
		}
	}
	body["officialSchedule"] = M{"fetchedAt": officialCalendar.FetchedAt}
	if len(events) > 0 {
		if status != 200 {
			warnings = append(warnings, lang.Text("本周部分日程暂不可用。", "Some events this week are unavailable."))
		}
		body["status"], body["stale"], status = "ready", false, 200
		officialPresent := false
		for _, raw := range events {
			event := obj(raw)
			if event["stale"] == true {
				body["stale"] = true
			}
			officialPresent = officialPresent || event["unofficial"] != true
		}
		if officialPresent && (body["updatedAt"] == nil || str(body["updatedAt"]) < officialCalendar.FetchedAt) {
			body["updatedAt"] = officialCalendar.FetchedAt
		}
		if officialPresent {
			body["fetchedAt"] = body["updatedAt"]
			body["source"] = M{"id": "calendar", "name": "US economic calendar", "label": lang.Text("经济日历", "Economic calendar"), "includesUnofficial": true}
		}
		delete(body, "code")
		delete(body, "error")
		delete(body, "retryAfterSeconds")
	}
	if len(warnings) > 0 || body["warnings"] != nil {
		body["warnings"] = warnings
	}
	delete(body, "items")
	return body, status
}
