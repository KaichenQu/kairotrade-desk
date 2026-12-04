package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var errAgentSchema = errors.New("SOURCE_SCHEMA_CHANGED")

func ptr[T any](v T) *T { return &v }

func optional(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// finishAgentRecords stamps, truncates and de-duplicates rows; ids ignore observedAt so they stay stable.
func finishAgentRecords(source string, in []AgentRecord, at time.Time) []AgentRecord {
	out := make([]AgentRecord, 0, len(in))
	seen := map[string]bool{}
	for _, r := range in {
		r.Source = source
		if r.Text != nil {
			if runes := []rune(*r.Text); len(runes) > 600 {
				r.Text = ptr(string(runes[:599]) + "…")
			}
		}
		r.ID, r.ObservedAt = "", ""
		id := hash(r)[:24]
		if seen[id] {
			continue
		}
		seen[id] = true
		r.ID, r.ObservedAt = id, iso(at)
		out = append(out, r)
	}
	return out
}

type kalshiEvents struct {
	Events *[]struct {
		EventTicker string `json:"event_ticker"`
		Title       string `json:"title"`
		StrikeDate  string `json:"strike_date"`
		Markets     *[]struct {
			YesSubTitle *string `json:"yes_sub_title"`
			LastPrice   *string `json:"last_price_dollars"`
		} `json:"markets"`
	} `json:"events"`
}

// kalshiParser reads the *_dollars strings; the legacy integer price fields are null.
func kalshiParser(id, pageURL string, events, perEvent int) func([][]byte, time.Time) (agentParsed, error) {
	return func(raws [][]byte, at time.Time) (agentParsed, error) {
		var body kalshiEvents
		if len(raws) != 1 || json.Unmarshal(raws[0], &body) != nil || body.Events == nil {
			return agentParsed{}, errAgentSchema
		}
		list := *body.Events
		sort.SliceStable(list, func(i, j int) bool { return list[i].StrikeDate < list[j].StrikeDate })
		rows, sourceRows := []AgentRecord{}, 0
		for i, event := range list {
			if event.EventTicker == "" || event.Markets == nil {
				return agentParsed{}, errAgentSchema
			}
			for j, market := range *event.Markets {
				sourceRows++
				if market.YesSubTitle == nil || market.LastPrice == nil {
					return agentParsed{}, errAgentSchema
				}
				price, e := strconv.ParseFloat(*market.LastPrice, 64)
				if e != nil || price < 0 || price > 1 {
					return agentParsed{}, errAgentSchema
				}
				if i < events && j < perEvent {
					rows = append(rows, AgentRecord{Agent: *market.YesSubTitle, Symbol: ptr(event.EventTicker), Direction: ptr("yes"), Since: optional(event.StrikeDate), Score: ptr(price), Text: optional(event.Title), URL: pageURL})
				}
			}
		}
		return agentParsed{Records: finishAgentRecords(id, rows, at), SourceRows: sourceRows}, nil
	}
}

type polymarketEvent struct {
	Slug    *string `json:"slug"`
	Title   string  `json:"title"`
	Markets *[]struct {
		Question      *string `json:"question"`
		GroupItem     string  `json:"groupItemTitle"`
		Outcomes      *string `json:"outcomes"`
		OutcomePrices *string `json:"outcomePrices"`
		EndDate       string  `json:"endDate"`
		Closed        bool    `json:"closed"`
		Active        *bool   `json:"active"`
	} `json:"markets"`
}

// parsePolymarket decodes the JSON-encoded outcomes/outcomePrices strings and keeps 8 markets per event.
func parsePolymarket(raws [][]byte, at time.Time) (agentParsed, error) {
	var events []polymarketEvent
	if len(raws) != 1 || json.Unmarshal(raws[0], &events) != nil {
		return agentParsed{}, errAgentSchema
	}
	rows, sourceRows := []AgentRecord{}, 0
	for _, event := range events {
		if event.Slug == nil || *event.Slug == "" || event.Markets == nil {
			return agentParsed{}, errAgentSchema
		}
		link := "https://polymarket.com/event/" + url.PathEscape(*event.Slug)
		group := []AgentRecord{}
		for _, market := range *event.Markets {
			sourceRows++
			if market.Question == nil || market.Outcomes == nil || market.OutcomePrices == nil {
				return agentParsed{}, errAgentSchema
			}
			var outcomes, prices []string
			if json.Unmarshal([]byte(*market.Outcomes), &outcomes) != nil || json.Unmarshal([]byte(*market.OutcomePrices), &prices) != nil || len(outcomes) != len(prices) || len(prices) == 0 {
				return agentParsed{}, errAgentSchema
			}
			price, e := strconv.ParseFloat(prices[0], 64)
			if e != nil || price < 0 || price > 1 {
				return agentParsed{}, errAgentSchema
			}
			if market.Closed || (market.Active != nil && !*market.Active) || outcomes[0] != "Yes" {
				continue
			}
			agent := strings.TrimSpace(market.GroupItem)
			if agent == "" {
				agent = strings.TrimSpace(*market.Question)
			}
			group = append(group, AgentRecord{Agent: agent, Symbol: ptr(*event.Slug), Direction: ptr("yes"), Since: optional(market.EndDate), Score: ptr(price), Text: optional(*market.Question), URL: link})
		}
		sort.SliceStable(group, func(i, j int) bool { return *group[i].Score > *group[j].Score })
		rows = append(rows, group[:min(8, len(group))]...)
	}
	return agentParsed{Records: finishAgentRecords("polymarket-fed", rows, at), SourceRows: sourceRows}, nil
}

func parseStocktwits(raws [][]byte, at time.Time) (agentParsed, error) {
	type trendingSymbol struct {
		Symbol string   `json:"symbol"`
		Title  string   `json:"title"`
		Rank   *int     `json:"rank"`
		Score  *float64 `json:"trending_score"`
		Trends struct {
			Summary string `json:"summary"`
		} `json:"trends"`
	}
	var body struct {
		Symbols *[]json.RawMessage `json:"symbols"`
	}
	if len(raws) != 1 || json.Unmarshal(raws[0], &body) != nil || body.Symbols == nil {
		return agentParsed{}, errAgentSchema
	}
	symbols := []trendingSymbol{}
	for _, raw := range *body.Symbols {
		var symbol trendingSymbol
		if json.Unmarshal(raw, &symbol) != nil || !agentSymbolRE.MatchString(strings.ToUpper(strings.TrimSpace(symbol.Symbol))) || symbol.Rank == nil || *symbol.Rank < 1 || symbol.Score == nil {
			continue
		}
		symbols = append(symbols, symbol)
	}
	sort.SliceStable(symbols, func(i, j int) bool { return *symbols[i].Rank < *symbols[j].Rank })
	rows := []AgentRecord{}
	for _, symbol := range symbols {
		ticker := strings.ToUpper(strings.TrimSpace(symbol.Symbol))
		text := fmt.Sprintf("Trending rank: %d. %s", *symbol.Rank, symbol.Trends.Summary)
		agent := strings.TrimSpace(symbol.Title)
		if agent == "" {
			agent = ticker
		}
		rows = append(rows, AgentRecord{Agent: agent, Symbol: ptr(ticker), Score: symbol.Score, Text: optional(text), URL: "https://stocktwits.com/symbol/" + url.PathEscape(ticker)})
	}
	// Popularity is not a trading direction; leave Direction and PnL absent.
	return agentParsed{Records: finishAgentRecords("stocktwits", rows, at), SourceRows: len(*body.Symbols)}, nil
}

func parseAI4Trade(raws [][]byte, at time.Time) (agentParsed, error) {
	var body struct {
		Agents *[]struct {
			ID     *int64   `json:"agent_id"`
			Name   string   `json:"name"`
			Return *float64 `json:"total_profit_percent"`
		} `json:"top_agents"`
	}
	if len(raws) != 1 || json.Unmarshal(raws[0], &body) != nil || body.Agents == nil {
		return agentParsed{}, errAgentSchema
	}
	rows := []AgentRecord{}
	for _, agent := range *body.Agents {
		name := strings.TrimSpace(agent.Name)
		if agent.ID == nil || name == "" || agent.Return == nil {
			return agentParsed{}, errAgentSchema
		}
		rows = append(rows, AgentRecord{Agent: name, Score: agent.Return, Text: ptr(fmt.Sprintf("Total return: %.2f%%.", *agent.Return)), URL: "https://ai4trade.ai"})
	}
	sort.SliceStable(rows, func(i, j int) bool { return *rows[i].Score > *rows[j].Score })
	return agentParsed{Records: finishAgentRecords("ai4trade", rows, at), SourceRows: len(*body.Agents)}, nil
}

// parseQuiverAI reads visible backtest metrics, not the asynchronously loaded holdings table.
func parseQuiverAI(raws [][]byte, at time.Time) (agentParsed, error) {
	if len(raws) != len(quiverAIURLs) {
		return agentParsed{}, errAgentSchema
	}
	rows := []AgentRecord{}
	for i, raw := range raws {
		doc, e := parsePublicHTML(string(raw))
		if e != nil {
			return agentParsed{}, e
		}
		headings := descendants(doc, "h1")
		strategy, e := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(quiverAIURLs[i], "https://www.quiverquant.com/strategies/s/"), "/"))
		if e != nil || len(headings) != 1 || strings.TrimSpace(nodeText(headings[0])) != strategy+" Strategy" {
			return agentParsed{}, errAgentSchema
		}
		metrics := map[string]string{}
		found := false
		for _, div := range descendants(doc, "div") {
			if !strings.Contains(" "+attribute(div, "class")+" ", " description-metrics ") {
				continue
			}
			if found {
				return agentParsed{}, errAgentSchema
			}
			found = true
			for _, label := range descendants(div, "strong") {
				values := descendants(label.Parent, "span")
				key := strings.TrimSpace(nodeText(label))
				if len(values) != 1 || metrics[key] != "" {
					return agentParsed{}, errAgentSchema
				}
				metrics[key] = strings.TrimSpace(nodeText(values[0]))
			}
		}
		value := metrics["Return (1Y)"]
		returnPct, e := strconv.ParseFloat(strings.TrimSuffix(value, "%"), 64)
		if e != nil || !strings.HasSuffix(value, "%") || math.IsNaN(returnPct) || math.IsInf(returnPct, 0) {
			return agentParsed{}, errAgentSchema
		}
		start := metrics["Backtest Start Date"]
		if _, e := time.Parse("2006-01-02", start); e != nil {
			return agentParsed{}, errAgentSchema
		}
		// Stable neutral names keep model-vendor branding out of product copy.
		variant := "Standard"
		if i%2 == 1 {
			variant = "Enhanced"
		}
		name := fmt.Sprintf("AI strategy %d - %s", i/2+1, variant)
		rows = append(rows, AgentRecord{Agent: name, Score: ptr(returnPct), Text: ptr("Backtested return since " + start + " (page label: 1Y): " + value + "."), URL: quiverAIURLs[i]})
	}
	return agentParsed{Records: finishAgentRecords("quiver-ai", rows, at), SourceRows: len(raws)}, nil
}
