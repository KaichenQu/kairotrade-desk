package ai

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

// collect builds the daily quote, chart, source frames and price-action reading.
// Without a symbol it reads the market block instead.
func (s *Service) collect(ctx context.Context, input ResearchInput, send func(M)) (M, error) {
	lang := core.Language(input.Lang)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if input.Symbol == "" {
		return s.collectMarket(ctx, input, send), nil
	}
	ticker := market.YahooTicker("", input.Symbol)
	result, e := s.loadDailyQuote(ctx, ticker)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		send(M{"warning": lang.Text("行情暂时不可用。", "Market data is temporarily unavailable.")})
		return M{"symbol": input.Symbol, "fetchedAt": nowISO(), "limitation": lang.Text("行情获取失败；没有可验证的现价、日线、新闻、公司申报、宏观或期权链数据。", "No verified quotes, daily bars, news, company filings, economic data, or option chains were available.")}, nil
	}
	snapshot := result.Value
	bars, rawBars := core.Array(snapshot["bars"]), snapshot["rawBars"]
	var barsAt any
	if len(bars) > 0 {
		barsAt = core.Object(bars[len(bars)-1])["time"]
	}
	if chart := BuildAnalysisChart(rawBars, input.Symbol, "1d", M{"id": "yahoo", "asOf": barsAt, "fetchedAt": snapshot["fetchedAt"], "verified": true}, lang); chart != nil {
		send(M{"chart": chart})
	}
	send(M{"source": M{"id": "yahoo", "label": lang.Text("行情 · ", "Quote · ") + input.Symbol, "asOf": snapshot["asOf"]}})
	if len(bars) == 0 {
		send(M{"warning": lang.Text("没有可用日线。", "No daily bars available.")})
	}
	context := M{"symbol": input.Symbol, "asOf": snapshot["asOf"], "fetchedAt": snapshot["fetchedAt"], "cached": result.Cached, "stale": result.Stale, "currency": snapshot["currency"], "price": snapshot["price"], "previousClose": snapshot["previousClose"], "dailyBars": bars, "limitation": lang.Text("行情可能延迟；本次研究未取得新闻、公司申报、宏观观测值、期权链或资金流。", "Quotes may be delayed. News, company filings, economic releases, option chains, and flows were unavailable.")}
	addPriceAction(context, rawBars, input, barsAt, send)
	return context, nil
}

// collectResearchEvidence adds the public evidence to data and, when any was found, rewrites the
// limitation sentence to match what the context now holds.
func (s *Service) collectResearchEvidence(ctx context.Context, input ResearchInput, data M, send func(M)) {
	lang := core.Language(input.Lang)
	symbol := input.Symbol
	if _, ticker, qualified := strings.Cut(symbol, ":"); qualified {
		symbol = ticker
	}
	fetchCtx, cancel := context.WithTimeout(core.WithLanguage(ctx, lang), 12*time.Second)
	defer cancel()
	results := make([]M, len(researchEvidence))
	slots := make(chan struct{}, 3)
	var workers sync.WaitGroup
	for index, spec := range researchEvidence {
		if spec.needsSymbol && symbol == "" {
			continue
		}
		workers.Add(1)
		go func(index int, spec evidenceSpec) {
			defer workers.Done()
			defer func() {
				if value := recover(); value != nil {
					core.Logger(s.app).Error("research_evidence_panic", "source", spec.kind, "request_id", core.RequestID(ctx), "cause", fmt.Sprintf("%T", value), "stack", string(debug.Stack()))
				}
			}()
			select {
			case slots <- struct{}{}:
			case <-fetchCtx.Done():
				return
			}
			defer func() { <-slots }()
			if fetchCtx.Err() != nil {
				return
			}
			evidence, err := s.market.ResearchEvidence(fetchCtx, spec.kind, symbol)
			if err == nil {
				results[index] = evidence
			}
		}(index, spec)
	}
	workers.Wait()

	// Apply results in source order; workers never mutate the shared context or stream.
	found := false
	for index, spec := range researchEvidence {
		evidence := results[index]
		items := core.Array(evidence["items"])
		if len(items) == 0 {
			continue
		}
		if spec.limit > 0 && len(items) > spec.limit {
			items = items[:spec.limit]
		}
		found = true
		data[spec.key] = M{"items": items, "asOf": evidence["asOf"], "fetchedAt": evidence["fetchedAt"], "stale": evidence["stale"], "status": evidence["status"], "warnings": evidence["warnings"]}
		source := core.Object(evidence["source"])
		send(M{"source": M{"id": source["id"], "asOf": evidence["asOf"], "detail": fmt.Sprintf(lang.Text("%d 条资料", "%d items"), len(items))}})
	}
	if found {
		data["limitation"] = limitationText(data, lang)
	}
}

// limitationText states which evidence the context holds; the model reads it as the boundary of the answer.
func limitationText(data M, lang core.Language) string {
	limitations := []string{}
	if snapshot, ok := data["market"].(M); ok {
		if snapshot["asOf"] == nil {
			limitations = append(limitations, lang.Text("未取得可验证的大盘行情", "no verified broad-market data"))
		} else {
			limitations = append(limitations, fmt.Sprintf(lang.Text("大盘快照截至 %s，按 5 分钟K线与日线汇总，可能延迟", "market data as of %s, based on 5-minute and daily bars that may be delayed"), snapshot["asOf"]))
		}
	} else if data["price"] == nil {
		limitations = append(limitations, lang.Text("未取得可验证的标的行情", "no verified quote"))
	} else {
		limitations = append(limitations, lang.Text("行情可能延迟", "quotes may be delayed"))
	}
	if data["filings"] == nil {
		limitations = append(limitations, lang.Text("未取得申报索引", "no filing index"))
	} else {
		limitations = append(limitations, lang.Text("申报索引不含财报正文或财务指标", "the filing index contains no financial statements or metrics"))
	}
	if data["news"] == nil {
		limitations = append(limitations, lang.Text("未取得与标的相关的新闻", "no relevant news"))
	} else {
		limitations = append(limitations, lang.Text("新闻仅含标题，未核对报道正文", "only news headlines were available"))
	}
	if data["macro"] == nil {
		limitations = append(limitations, lang.Text("未取得宏观观测值", "no economic releases"))
	} else {
		limitations = append(limitations, lang.Text("宏观数据仅含 CPI 同比及失业率，不含利率", "Economic data covers CPI and unemployment, without interest rates"))
	}
	return strings.Join(append(limitations, lang.Text("未取得期权链或资金流", "no option chains or flows")), lang.Text("；", "; ")) + lang.Text("。", ".")
}
