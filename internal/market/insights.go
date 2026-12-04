package market

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func day(v any) (time.Time, bool) {
	s := str(v)
	if !dateRE.MatchString(s) {
		return time.Time{}, false
	}
	t, e := time.Parse("2006-01-02", s[:10])
	return t, e == nil
}
func orderedSet(set map[string]bool) []string {
	a := []string{}
	for v := range set {
		a = append(a, v)
	}
	sort.Strings(a)
	return a
}
func usd(v float64) string {
	s := fmt.Sprintf("%.0f", v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return "$" + s
}

// English counts read "1 reporting party", not "1 reporting parties".
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

type tickerInsight struct {
	ticker                             string
	buys, sells, total                 int
	actors, ranges                     map[string]bool
	buyGross, sellGross, short, volume float64
}

func buildDisclosureInsights(dataset string, rows []any, symbol string, now time.Time, lang string) M {
	t := core.Language(lang).Text
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -29)
	coverage := M{"inputRows": 0, "eligibleRows": 0, "missingDateRows": 0, "excludedFutureRows": 0, "outsideWindowRows": 0, "invalidRows": 0}
	inc := func(k string) { coverage[k] = int(n(coverage[k])) + 1 }
	actors, ranges := map[string]bool{}, map[string]bool{}
	tickers := map[string]*tickerInsight{}
	lags := []float64{}
	buys, sells, others, valued, validVolumes := 0, 0, 0, 0, 0
	buyGross, sellGross, short, totalVolume := 0.0, 0.0, 0.0, 0.0
	for _, raw := range rows {
		row := obj(raw)
		ticker := str(row["ticker"])
		if !tickerRE.MatchString(ticker) {
			inc("invalidRows")
			continue
		}
		if symbol != "" && ticker != symbol {
			continue
		}
		inc("inputRows")
		if dataset != "offexchange" {
			trade, tok := day(row["transactionDate"])
			disclosure, dok := day(row["disclosureDate"])
			if tok && trade.After(today) || dok && disclosure.After(today) {
				inc("excludedFutureRows")
				continue
			}
			if !tok {
				inc("missingDateRows")
				continue
			}
			if trade.Before(start) {
				inc("outsideWindowRows")
				continue
			}
			if dok && !disclosure.Before(trade) {
				lags = append(lags, disclosure.Sub(trade).Hours()/24)
			}
		}
		inc("eligibleRows")
		actor := strings.TrimSpace(str(row["actor"]))
		if actor != "" {
			actors[actor] = true
		}
		entry := tickers[ticker]
		if entry == nil {
			entry = &tickerInsight{ticker: ticker, actors: map[string]bool{}, ranges: map[string]bool{}}
			tickers[ticker] = entry
		}
		entry.total++
		if actor != "" {
			entry.actors[actor] = true
		}
		if dataset == "offexchange" {
			sv, tv := positive(row["offexchangeShortVolume"]), positive(row["offexchangeTotalVolume"])
			if sv != nil && tv != nil && n(tv) > 0 && n(sv) <= n(tv) && n(sv) == math.Trunc(n(sv)) && n(tv) == math.Trunc(n(tv)) && totalVolume+n(tv) <= 9007199254740991 && short+n(sv) <= 9007199254740991 {
				short += n(sv)
				totalVolume += n(tv)
				validVolumes++
				entry.short += n(sv)
				entry.volume += n(tv)
			}
			continue
		}
		action := str(row["action"])
		if action == "buy" {
			buys++
			entry.buys++
		} else if action == "sell" {
			sells++
			entry.sells++
		} else {
			others++
		}
		if dataset == "congress" {
			if amount := strings.TrimSpace(str(row["amountRange"])); amount != "" {
				ranges[amount] = true
				entry.ranges[amount] = true
			}
		}
		if dataset == "insiders" && (action == "buy" || action == "sell") {
			shares, price := positive(row["shares"]), positive(row["pricePerShare"])
			if shares != nil && price != nil {
				gross := n(shares) * n(price)
				if !math.IsInf(gross, 0) && !math.IsNaN(gross) && buyGross+sellGross+gross <= 9007199254740991 {
					valued++
					if action == "buy" {
						buyGross += gross
						entry.buyGross += gross
					} else {
						sellGross += gross
						entry.sellGross += gross
					}
				}
			}
		}
	}
	sort.Float64s(lags)
	var median any
	if len(lags) > 0 {
		median = (lags[(len(lags)-1)/2] + lags[len(lags)/2]) / 2
	}
	direction, label := "insufficient", t("有效买卖记录不足", "Insufficient buy and sell records")
	if dataset == "offexchange" {
		direction = "not_applicable"
	} else if buys+sells > 0 {
		direction, label = "balanced", t("买卖笔数相同", "Equal buy and sell counts")
		if buys > sells {
			direction, label = "buy_dominant", t("买入笔数较多", "More buy transactions")
		} else if sells > buys {
			direction, label = "sell_dominant", t("卖出笔数较多", "More sell transactions")
		}
	}
	entries := []*tickerInsight{}
	for _, entry := range tickers {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if dataset == "offexchange" && a.volume != b.volume {
			return a.volume > b.volume
		}
		if dataset != "offexchange" && a.total != b.total {
			return a.total > b.total
		}
		return a.ticker < b.ticker
	})
	if len(entries) > 5 {
		entries = entries[:5]
	}
	tickerRows := []any{}
	for _, entry := range entries {
		actors := len(entry.actors)
		interpretation := fmt.Sprintf(
			t("买入 %[1]d 笔、卖出 %[2]d 笔，涉及 %[3]d 位申报主体。", "%d buy and %d sell transactions involving %d %s."),
			entry.buys, entry.sells, actors, plural(actors, "reporting party", "reporting parties"),
		)
		v := M{"ticker": entry.ticker, "buyEvents": entry.buys, "sellEvents": entry.sells, "totalEvents": entry.total, "actorCount": actors, "interpretation": interpretation}
		if dataset == "insiders" {
			v["buyGrossValueUSD"], v["sellGrossValueUSD"] = entry.buyGross, entry.sellGross
		}
		if dataset == "congress" {
			v["amountRanges"] = orderedSet(entry.ranges)
		}
		if dataset == "offexchange" {
			v["observedShortVolume"], v["observedTotalVolume"], v["shortVolumePercent"] = entry.short, entry.volume, nil
			if entry.volume > 0 {
				v["shortVolumePercent"] = entry.short / entry.volume * 100
			}
		}
		tickerRows = append(tickerRows, v)
	}
	var leader *tickerInsight
	if len(entries) > 0 {
		leader = entries[0]
	}
	var shortPct any
	if totalVolume > 0 {
		shortPct = short / totalVolume * 100
	}
	card := func(id, title, value, detail, tone string) M {
		return M{"id": id, "title": title, "value": value, "detail": detail, "tone": tone}
	}
	cards := []any{}
	window := M{"days": 30, "startDate": start.Format("2006-01-02"), "endDate": today.Format("2006-01-02"), "basis": "transaction_date"}
	summary := M{"buyEvents": buys, "sellEvents": sells, "otherEvents": others, "actorCount": len(actors), "tickerCount": len(tickers), "direction": direction, "medianDisclosureLagDays": median, "lagSampleCount": len(lags)}
	if dataset == "offexchange" {
		value := t("暂无有效成交量", "No valid volume available")
		if shortPct != nil {
			value = fmt.Sprintf("%.1f%%", n(shortPct))
		}
		active, detail := t("暂无有效成交量", "No valid volume available"), ""
		if leader != nil && leader.volume > 0 {
			active, detail = leader.ticker, t("覆盖总成交量 ", "Covered total volume: ")+strings.TrimPrefix(usd(leader.volume), "$")+t(" 股。", " shares.")
		}
		cards = []any{card("short-volume", t("卖空成交占比", "Observed short-volume share"), value, fmt.Sprintf(t("%d 条有效记录", "%d valid records"), validVolumes), "neutral"), card("active-ticker", t("页面覆盖成交量最多", "Highest volume in page coverage"), active, detail, "neutral"), card("coverage", t("数据覆盖范围", "Data coverage"), fmt.Sprintf(t("%d 条成交量记录", "%d volume records"), validVolumes), "", "neutral")}
		window = M{"days": nil, "startDate": nil, "endDate": nil, "basis": "source_page_period", "sourcePeriod": disclosurePeriod(sourcePeriod, core.Language(lang))}
		summary["observedShortVolume"], summary["observedTotalVolume"], summary["validVolumeRows"], summary["shortVolumePercent"] = short, totalVolume, validVolumes, shortPct
	} else {
		tone := "neutral"
		if direction == "buy_dominant" {
			tone = "positive"
		} else if direction == "sell_dominant" {
			tone = "negative"
		}
		detail := fmt.Sprintf(t("买入 %d 笔 · 卖出 %d 笔", "Buys %d · Sells %d"), buys, sells)
		if others > 0 {
			detail += fmt.Sprintf(t(" · 其他 %d 笔", " · Other %d"), others)
		}
		directionCard := card("direction", t("近30日交易方向", "Transaction direction over 30 days"), label, detail, tone)
		active, activeDetail := t("暂无符合窗口的标的", "No symbols in the window"), ""
		if leader != nil {
			active = leader.ticker
			actors := len(leader.actors)
			activeDetail = fmt.Sprintf(
				t("%[1]d 笔记录，涉及 %[3]d 位申报主体。", "%d %s involving %d %s."),
				leader.total, plural(leader.total, "record", "records"), actors, plural(actors, "reporting party", "reporting parties"),
			)
		}
		activeCard := card("active-ticker", t("样本中记录最多的标的", "Symbol with the most sample records"), active, activeDetail, "neutral")
		lagValue := t("日期样本不足", "Insufficient date samples")
		if median != nil {
			lagValue = decimal(n(median)) + t(" 天", " days")
		}
		lagCard := card("disclosure-lag", t("交易到披露的典型间隔", "Typical transaction-to-disclosure lag"), lagValue, fmt.Sprintf(t("%d 笔日期配对的中位数", "Median of %d date pairs"), len(lags)), "neutral")
		if dataset == "congress" {
			cards = []any{directionCard, activeCard, lagCard}
			summary["amountRanges"] = orderedSet(ranges)
		} else {
			grossValue := t("金额字段不足", "Insufficient value data")
			if valued > 0 {
				grossValue = usd(buyGross + sellGross)
			}
			cards = []any{directionCard, card("gross-value", t("已披露交易估算总额", "Estimated gross disclosed value"), grossValue, fmt.Sprintf(t("买入 %s · 卖出 %s；%d 笔具备股数和价格。", "Buys %s · Sells %s; %d transactions include shares and price."), usd(buyGross), usd(sellGross), valued), "neutral"), activeCard}
			summary["buyGrossValueUSD"], summary["sellGrossValueUSD"], summary["valuedEvents"] = buyGross, sellGross, valued
		}
	}
	return M{"version": 1, "dataset": dataset, "symbol": symbol, "window": window, "coverage": coverage, "summary": summary, "cards": cards, "tickers": tickerRows}
}
