// Package priceaction computes transparent observations from supplied OHLC only.
package priceaction

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type M = map[string]any
type bar struct {
	time                          string
	stamp, open, high, low, close float64
}

const safe = 9007199254740991

func (b bar) unix() int64 { return int64(b.stamp / 1000) }

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int:
		return float64(n), true
	case json.Number:
		f, e := n.Float64()
		return f, e == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func parseTime(v any) (float64, bool) {
	if n, ok := num(v); ok {
		return n * 1000, math.Abs(n*1000) <= 8.64e15
	}
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02", "2006-01-02 15:04:05"} {
		if t, e := time.Parse(layout, s); e == nil {
			return float64(t.UnixMilli()), true
		}
	}
	return 0, false
}
func parse(v any) (bar, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return bar{}, false
	}
	o, a := num(m["open"])
	h, b := num(m["high"])
	l, c := num(m["low"])
	cl, d := num(m["close"])
	raw := m["time"]
	if raw == nil {
		raw = m["t"]
	}
	stamp, e := parseTime(raw)
	if !(a && b && c && d && e) || math.Abs(o) > safe || math.Abs(h) > safe || math.Abs(l) > safe || math.Abs(cl) > safe || h < l || h < math.Max(o, cl) || l > math.Min(o, cl) {
		return bar{}, false
	}
	return bar{iso(time.UnixMilli(int64(stamp))), stamp, o, h, l, cl}, true
}

var sourceDefinitions = map[string]struct {
	n int
	t core.Bilingual
	f string
}{"acceptance": {4, core.Copy("确认突破与价格接受", "Breakout acceptance"), "acceptance.svg"}, "failure": {5, core.Copy("失败突破与结构重分类", "Failed breakouts and structure"), "failed-breakout.svg"}, "confirmation": {7, core.Copy("信号柱与后续跟随", "Signal bars and follow-through"), "signal-followthrough.svg"}, "pressure": {8, core.Copy("连续实体、影线与重叠", "Bodies, wicks, and overlap"), "candle-pressure.svg"}, "location": {10, core.Copy("区间边缘与区间中部", "Range edges and midpoint"), "range-location.svg"}}

func source(key string, lang core.Language) M {
	d := sourceDefinitions[key]
	return M{"caseNumber": d.n, "title": d.t.Text(lang), "origin": lang.Text("本地价格行为规则", "Price-action rules"), "url": "/methods/price-action", "diagramUrl": "/price-action/diagrams/" + d.f}
}
func shape(b bar) M {
	r := b.high - b.low
	body, pos := 0.0, 0.5
	if r != 0 {
		body = math.Abs(b.close-b.open) / r
		pos = (b.close - b.low) / r
	}
	direction := "flat"
	if b.close > b.open {
		direction = "up"
	} else if b.close < b.open {
		direction = "down"
	}
	return M{"time": b.time, "range": r, "bodyRatio": body, "closePosition": pos, "upperWick": b.high - math.Max(b.open, b.close), "lowerWick": math.Min(b.open, b.close) - b.low, "direction": direction}
}

// Analyze never drops invalid candles or sorts supplied bars to manufacture a pattern.
func Analyze(input any, lastBarClosed bool, lang core.Language) M {
	return analyze(input, lastBarClosed, "", lang)
}
func analyze(input any, closed bool, timeframe string, lang core.Language) M {
	text := lang.Text
	limitations := []any{text("只描述所给 OHLC；不含成交明细、新闻、订单流或更高周期背景。", "Uses the supplied OHLC bars only."), text("参考区间及实体/位置阈值是本应用的透明观察规则，不代表统计胜率。", "Range, body, and close-position thresholds are observation rules. They do not estimate win rates."), text("有限窗口不能证明趋势、H2/L2、楔形或主要反转；这些名称仍需结合完整结构核验。", "Check the full chart before confirming a trend, H2/L2, wedge, or major reversal.")}
	base := M{"available": false, "status": "insufficient_data", "observations": []any{}, "limitations": limitations, "sources": []any{}}
	raw, ok := input.([]any)
	if !ok {
		if b, yes := input.([]map[string]any); yes {
			raw = make([]any, len(b))
			for i := range b {
				raw[i] = b[i]
			}
			ok = true
		}
	}
	if !ok {
		base["status"] = "invalid_data"
		base["reason"] = text("需要按时间顺序提供 OHLC 数组。", "Provide OHLC bars in chronological order.")
		return base
	}
	if len(raw) > 2000 {
		base["status"] = "invalid_data"
		base["reason"] = text("单次最多检查 2000 根 K 线。", "Provide up to 2,000 bars.")
		return base
	}
	bars, valid := readBars(raw)
	if !valid {
		base["status"] = "invalid_data"
		base["reason"] = text("K 线价格无效、时间重复或未按时间递增；不跳过坏柱拼接形态。", "Bar prices must be valid and times must increase without duplicates. Invalid bars are never skipped to form a pattern.")
		return base
	}
	if len(bars) < 22 {
		base["barsUsed"] = len(bars)
		base["reason"] = text("数据不足。", "Insufficient data.")
		return base
	}
	if len(bars) > 82 {
		bars = bars[len(bars)-82:]
	}
	prior := bars[len(bars)-22 : len(bars)-2]
	signal, latest := bars[len(bars)-2], bars[len(bars)-1]
	high, low := prior[0].high, prior[0].low
	for _, b := range prior {
		high = math.Max(high, b.high)
		low = math.Min(low, b.low)
	}
	width := high - low
	var position any
	if width > 0 {
		position = (latest.close - low) / width
	}
	confirmation := "provisional"
	if closed {
		confirmation = "closed_bar_observation"
	} else {
		limitations = append(limitations, text("最后一根是否收盘未经确认，涉及该柱的观察均为临时观察，不能作为已收盘确认。", "The last bar may still be open. Treat any observation involving it as provisional."))
	}
	observations := []any{}
	sources := []any{}
	seen := map[int]bool{}
	add := func(id, title, key string, values M, interpretation, invalidation, direction string) {
		s := source(key, lang)
		observations = append(observations, M{"id": id, "title": title, "direction": direction, "confirmation": confirmation, "barTimes": []string{signal.time, latest.time}, "values": values, "interpretation": interpretation, "invalidation": invalidation, "source": s})
		n := s["caseNumber"].(int)
		if !seen[n] {
			sources = append(sources, s)
			seen[n] = true
		}
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	if width > 0 {
		if signal.close > high && latest.close > high {
			add("two_closes_above_reference", text("参考上沿外连续收盘", "Two closes above the reference range"), "acceptance", M{"boundary": high, "closes": []float64{signal.close, latest.close}}, text("最后两根收盘都高于参考高点，提供短时外侧停留证据；仍需观察回测。", "The last two bars closed above the reference high. Watch for a retest."), fmt.Sprintf(text("若后续收盘重回 %s 下方，撤销外侧停留解释。", "A close back below %s invalidates the breakout read."), f(high)), "up")
		}
		if signal.close < low && latest.close < low {
			add("two_closes_below_reference", text("参考下沿外连续收盘", "Two closes below the reference range"), "acceptance", M{"boundary": low, "closes": []float64{signal.close, latest.close}}, text("最后两根收盘都低于参考低点，提供短时外侧停留证据；仍需观察回测。", "The last two bars closed below the reference low. Watch for a retest."), fmt.Sprintf(text("若后续收盘重回 %s 上方，撤销外侧停留解释。", "A close back above %s invalidates the breakout read."), f(low)), "down")
		}
		inside := latest.close >= low && latest.close <= high
		if signal.close > high && inside {
			add("upside_breakout_reentered", text("上侧尝试后收回参考区间", "Break above the range reversed"), "failure", M{"boundary": high, "previousClose": signal.close, "latestClose": latest.close}, text("前一根收在上沿外，最新收盘已回到原参考范围；上侧接受尚未成立，不自动推导做空。", "The previous bar closed above the range. The latest bar closed back inside. A failed breakout alone is insufficient to confirm a short."), fmt.Sprintf(text("若随后再次收上 %s 并出现跟随，需要重新评价突破。", "Reassess the breakout if price closes back above %s and follows through."), f(high)), "up")
		}
		if signal.close < low && inside {
			add("downside_breakout_reentered", text("下侧尝试后收回参考区间", "Break below the range reversed"), "failure", M{"boundary": low, "previousClose": signal.close, "latestClose": latest.close}, text("前一根收在下沿外，最新收盘已回到原参考范围；下侧接受尚未成立，不自动推导做多。", "The previous bar closed below the range. The latest bar closed back inside. A failed breakout alone is insufficient to confirm a long."), fmt.Sprintf(text("若随后再次收下 %s 并出现跟随，需要重新评价突破。", "Reassess the breakout if price closes back below %s and follows through."), f(low)), "down")
		}
		p := position.(float64)
		location := text("参考区间内部", "inside the reference range")
		if p < 0 {
			location = text("参考下沿外", "below the reference low")
		} else if p > 1 {
			location = text("参考上沿外", "above the reference high")
		} else if p <= 0.2 {
			location = text("参考下侧五分之一区域", "in the bottom fifth of the reference range")
		} else if p >= 0.8 {
			location = text("参考上侧五分之一区域", "in the top fifth of the reference range")
		}
		add("reference_location", text("先核对价格位置", "Check price location"), "location", M{"low": low, "high": high, "close": latest.close, "position": position}, fmt.Sprintf(text("当前收盘处于%s。滚动最高最低价只是定位参考，不能单独证明交易区间。", "The latest close is %s. Rolling highs and lows are reference levels and do not establish a trading range."), location), text("后续范围扩大或边界被持续穿越时，重新计算位置和结构。", "Reassess the range if it widens or price trades through its boundaries repeatedly."), "neutral")
	} else {
		limitations = append(limitations, text("参考价格范围为零，无法计算有效边界或位置，不推导突破。", "The reference range has zero width. No breakout can be measured."))
	}
	ss, ls := shape(signal), shape(latest)
	up := ss["direction"] == "up" && ss["bodyRatio"].(float64) >= 0.6 && ss["closePosition"].(float64) >= 0.75
	down := ss["direction"] == "down" && ss["bodyRatio"].(float64) >= 0.6 && ss["closePosition"].(float64) <= 0.25
	if up || down {
		direction := "down"
		followed := latest.close < signal.low
		invalidate := fmt.Sprintf(text("若升破信号柱高点 %s，该两柱延续解释需撤销。", "A move above the signal bar high at %s invalidates the continuation read."), f(signal.high))
		if up {
			direction = "up"
			followed = latest.close > signal.high
			invalidate = fmt.Sprintf(text("若跌破信号柱低点 %s，该两柱延续解释需撤销。", "A move below the signal bar low at %s invalidates the continuation read."), f(signal.low))
		}
		id, title, interpretation := "signal_not_followed", text("实体柱尚未取得越界收盘", "Signal bar lacks follow-through"), text("前一根实体和收盘提供方向线索，但后一根尚未收过其极值；信号外观不能替代后续确认。", "The prior bar shows directional pressure, but the next bar has yet to close beyond its extreme.")
		if followed {
			id, title, interpretation = "signal_followed", text("实体柱后出现越界收盘", "Signal bar has follow-through"), text("前一根实体较大且靠近方向极值收盘，后一根收盘越过它的极值；这是两根柱之间的跟随证据，不能据此命名 H2/L2。", "The signal bar had a large body and closed near its extreme. The next bar closed beyond that extreme. These two bars alone do not establish H2/L2.")
		}
		add(id, title, "confirmation", M{"signalHigh": signal.high, "signalLow": signal.low, "signalBodyRatio": ss["bodyRatio"], "latestClose": latest.close}, interpretation, invalidate, direction)
	}
	recent := bars[len(bars)-8:]
	rising, falling := 0, 0
	path, overlapSum := 0.0, 0.0
	overlapCount := 0
	for i := 1; i < len(recent); i++ {
		a, b := recent[i-1], recent[i]
		if b.close > a.close {
			rising++
		} else if b.close < a.close {
			falling++
		}
		path += math.Abs(b.close - a.close)
		smaller := math.Min(a.high-a.low, b.high-b.low)
		if smaller > 0 {
			overlapSum += math.Max(0, math.Min(a.high, b.high)-math.Max(a.low, b.low)) / smaller
			overlapCount++
		}
	}
	var overlap any
	if overlapCount > 0 {
		overlap = overlapSum / float64(overlapCount)
	}
	eff := 0.0
	if path > 0 {
		eff = math.Abs(recent[len(recent)-1].close-recent[0].close) / path
	}
	if !seen[8] {
		sources = append(sources, source("pressure", lang))
	}
	var tf any
	if timeframe != "" {
		tf = timeframe
	}
	return M{"available": true, "status": "observations", "barsUsed": len(bars), "lastBarTime": latest.time, "timeframe": tf, "lastBarClosed": closed, "referenceRange": M{"lookback": 20, "high": high, "low": low, "lastClosePosition": position, "excludesLastBars": 2}, "candleEvidence": M{"signal": ss, "latest": ls}, "recentEvidence": M{"bars": 8, "risingCloses": rising, "fallingCloses": falling, "meanAdjacentOverlap": overlap, "directionalEfficiency": eff, "source": source("pressure", lang)}, "observations": observations, "sources": sources, "limitations": limitations, "method": M{"referenceWindow": 20, "signalBodyRatio": 0.6, "favorableCloseFraction": 0.25, "edgeFraction": 0.2, "policy": "observations_only_no_orders_no_probability"}}
}

var supportedIntervals = map[string]bool{"1m": true, "5m": true, "15m": true, "30m": true, "1h": true, "4h": true, "1d": true, "1w": true, "1M": true}

var symbolRE = regexp.MustCompile(`(?i)^(?:[A-Z][A-Z0-9_]{0,15}:)?[A-Z0-9^][A-Z0-9.!^=-]{0,23}$`)

// readBars never drops invalid candles or sorts supplied bars to manufacture a pattern.
func readBars(raw []any) ([]bar, bool) {
	bars := make([]bar, len(raw))
	for i, v := range raw {
		b, valid := parse(v)
		if !valid || (i > 0 && b.stamp <= bars[i-1].stamp) {
			return nil, false
		}
		bars[i] = b
	}
	return bars, true
}

func Evaluate(input map[string]any, lang core.Language) (map[string]any, error) {
	text := lang.Text
	raw, ok := input["bars"].([]any)
	if !ok || len(raw) > 500 {
		return nil, errors.New(text("请提供最多 500 根按时间递增的 OHLC K 线。", "Provide up to 500 OHLC bars in chronological order."))
	}
	symbol := ""
	if v, present := input["symbol"]; present {
		s, yes := v.(string)
		if !yes || len(s) > 40 || !symbolRE.MatchString(strings.TrimSpace(s)) {
			return nil, errors.New(text("价格行为标的代码格式不正确。", "Enter a valid ticker for the price-action review."))
		}
		symbol = strings.ToUpper(strings.TrimSpace(s))
	}
	interval := "1d"
	if v, present := input["interval"]; present {
		interval, _ = v.(string)
	}
	if !supportedIntervals[interval] {
		return nil, errors.New(text("价格行为周期不受支持。", "Choose a supported chart interval."))
	}
	closed := false
	if v, present := input["lastBarClosed"]; present {
		var yes bool
		closed, yes = v.(bool)
		if !yes {
			return nil, errors.New(text("K 线收盘状态必须是布尔值。", "Specify whether the last bar is closed."))
		}
	}
	out := analyze(raw, closed, interval, lang)
	if out["status"] == "invalid_data" {
		return nil, errors.New(strings.NewReplacer(displayPairs(lang)...).Replace(out["reason"].(string)))
	}
	out["limitations"] = append(out["limitations"].([]any), text("OHLC 由调用方提供，未向行情源独立核验；收盘状态也仅按调用方声明处理。", "Bar prices and closing status are as supplied with the request."))
	if symbol == "" {
		out["symbol"] = nil
	} else {
		out["symbol"] = symbol
	}
	out["interval"] = interval
	out["dataOrigin"] = "client_supplied_ohlc"
	return out, nil
}

// displayCopy shortens the report's sentences for the page. The full sentences are what the model reads, so a
// copy cleanup edits this table, never the text in analyze (TestDisplayLeavesModelCopyIntact).
func displayPairs(lang core.Language) []string {
	text := lang.Text
	return []string{
		text("，提供短时外侧停留证据；仍需观察回测。", " Watch for a retest."), text("。", ""),
		text("最新收盘已回到原参考范围；上侧接受尚未成立，不自动推导做空。", "The latest bar closed back inside. A failed breakout alone is insufficient to confirm a short."), text("最新收盘已回到参考区间。", "The latest bar closed back inside."),
		text("最新收盘已回到原参考范围；下侧接受尚未成立，不自动推导做多。", "The latest bar closed back inside. A failed breakout alone is insufficient to confirm a long."), text("最新收盘已回到参考区间。", "The latest bar closed back inside."),
		text("先核对价格位置", "Check price location"), text("价格位置", "Price location"),
		text("。滚动最高最低价只是定位参考，不能单独证明交易区间。", " Rolling highs and lows are reference levels and do not establish a trading range."), text("。", ""),
		text("后续范围扩大或边界被持续穿越时，重新计算位置和结构。", "Reassess the range if it widens or price trades through its boundaries repeatedly."), text("", ""),
		text("前一根实体和收盘提供方向线索，但后一根尚未收过其极值；信号外观不能替代后续确认。", "The prior bar shows directional pressure, but the next bar has yet to close beyond its extreme."), text("后一根尚未收过信号柱极值。", "The next bar has yet to close beyond the signal bar’s extreme."),
		text("；这是两根柱之间的跟随证据，不能据此命名 H2/L2。", " These two bars alone do not establish H2/L2."), text("。", ""),
		text("；不跳过坏柱拼接形态。", " Invalid bars are never skipped to form a pattern."), text("。", ""),
	}
}

// Display is the report as the price-action page receives it: no limitations and the short sentences. It copies
// what it changes, so the report passed to Prompt keeps every sentence.
func Display(report M, lang core.Language) M {
	displayCopy := strings.NewReplacer(displayPairs(lang)...)
	out := maps.Clone(report)
	delete(out, "limitations")
	if reason, ok := out["reason"].(string); ok {
		out["reason"] = displayCopy.Replace(reason)
	}
	observations := []any{}
	for _, raw := range report["observations"].([]any) {
		o := maps.Clone(raw.(M))
		for _, key := range []string{"title", "interpretation", "invalidation"} {
			o[key] = displayCopy.Replace(o[key].(string))
		}
		observations = append(observations, o)
	}
	out["observations"] = observations
	return out
}

func Prompt(report map[string]any, lang core.Language) string {
	b, _ := json.Marshal(report)
	return lang.Text(
		"价格行为辅助观察：先核对背景与位置，再区分信号、跟随和收回；突破失败不等于自动反向操作。\n以下是确定性 OHLC 计算结果与有条件的观察提示，不是交易指令。它们不能自动覆盖既有 Canonical C0–C5 或完整图表背景。参考窗口和实体阈值是应用方法，不代表统计标准；不得据此生成胜率、收益率或必然走势。\n区分实际测量、可能解释和下一步确认/失效条件。未收盘或收盘状态未知时保持临时观察；不足或无效数据时不要补造形态。站内方法和图解用于解释规则，不证明当前行情或图形已经成立。",
		"Price-action observations: check the context and price location first, then distinguish signals, follow-through, and returns into the range. A failed breakout alone does not justify a trade in the opposite direction.\nThe following deterministic OHLC calculations and conditional observations are reference material, not trade instructions. Consider them alongside Canonical C0–C5 and the full chart context. The reference windows and bar-body thresholds are application rules, not statistical benchmarks. Do not infer win rates, returns, or inevitable price moves.\nDistinguish measurements, possible interpretations, and the next confirmation or invalidation conditions. Treat observations as provisional when the bar is open or its status is unknown. Do not invent patterns from insufficient or invalid data. Use the site's methods and illustrations to explain rules, not to prove a pattern in the current market.",
	) + "\n" + string(b)
}
