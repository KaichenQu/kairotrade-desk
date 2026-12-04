package market

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"kairotrade/internal/core"
)

// ResearchEvidence reuses the configured public-data loaders and their cache and rate limits.
func (s *Service) ResearchEvidence(ctx context.Context, kind, symbol string) (M, error) {
	lang := core.ContextLanguage(ctx)
	if kind == "events-news" {
		if s.app.Get("FINNHUB_API_KEY", "") == "" {
			return nil, errors.New("news unconfigured")
		}
		result := s.publicSnapshot(ctx, kindNews, "general")
		if result == nil {
			return nil, errors.New("news snapshot pending")
		}
		rows := []any{}
		for _, raw := range arr(localizeNews(result, lang)["articles"]) {
			article := obj(raw)
			if symbol != "" {
				matches := false
				for _, related := range strings.Split(str(article["ticker"]), ",") {
					matches = matches || strings.EqualFold(strings.TrimSpace(related), symbol)
				}
				if !matches {
					continue
				}
			}
			rows = append(rows, M{"title": article["title"], "publishedAt": article["published_at"]})
			if len(rows) == 6 {
				break
			}
		}
		return M{"source": M{"id": "finnhub", "label": lang.Text("新闻", "News")}, "items": rows, "fetchedAt": result["fetchedAt"], "stale": s.newsStale(result)}, nil
	}
	var result M
	var status int
	switch kind {
	case "fundamental", "events-filings":
		if !secSymbol.MatchString(symbol) {
			return nil, errors.New("SEC ticker unavailable")
		}
		result, status = s.filingsData(ctx, symbol)
		result["items"] = withoutRecordURLs(arr(result["items"]))
	case "calendar":
		result, status = s.calendarData(ctx, 7)
		items := []any{}
		for _, raw := range withoutRecordURLs(arr(result["events"])) {
			event := obj(raw)
			if event["impact"] != "high" {
				continue
			}
			event["unofficial"] = event["source"] == "ForexFactory"
			delete(event, "source")
			at, _ := time.Parse(time.RFC3339, str(event["time"]))
			items = append(items, M{"summary": fmt.Sprintf(lang.Text("北京时间 %s，%s（高影响）。", "%s Beijing time: %s (high impact)."), at.In(time.FixedZone("CST", 8*60*60)).Format("2006-01-02 15:04"), str(event["name"])), "event": event})
		}
		result["items"] = items
	case "cot":
		symbol = cotSymbol(symbol)
		if symbol == "" {
			return nil, errors.New("COT symbol unavailable")
		}
		result, status = s.cotData(ctx, symbol)
		reports := arr(result["reports"])
		result["items"] = []any{}
		if len(reports) > 0 {
			report := obj(reports[0])
			result["items"] = []any{M{"summary": fmt.Sprintf(lang.Text("%s 非商业净头寸 %.0f，周变化 %+.0f。", "%s: non-commercial net position %.0f, weekly change %+.0f."), str(report["date"]), n(report["net"]), n(report["netChange"])), "report": report}}
		}
	case "macro":
		result, status = s.macroData(ctx)
		localizeMacroItems(result, lang)
	default:
		return nil, errors.New("unknown research evidence")
	}
	if status != 200 {
		return nil, errors.New("research evidence unavailable")
	}
	source := obj(result["source"])
	return M{"source": M{"id": source["id"]}, "items": result["items"], "asOf": result["asOf"], "fetchedAt": result["fetchedAt"], "stale": result["stale"], "status": result["status"], "warnings": result["warnings"]}, nil
}
