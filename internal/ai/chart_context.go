package ai

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"kairotrade/internal/core"
)

var chartInterval = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
var chartNewYork = func() *time.Location {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return location
}()

type chartContextError struct{}

func (e *chartContextError) Error() string { return e.Text(core.English) }

func (*chartContextError) Text(lang core.Language) string {
	return lang.Text("图表上下文格式无效，请检查标的、周期、时间范围、指标与价位数量。", "Check the chart symbol, interval, time range, indicators, and number of levels.")
}

func chartText(raw any, limit int) (string, bool) {
	text, ok := raw.(string)
	return text, ok && strings.TrimSpace(text) != "" && len(utf16.Encode([]rune(text))) <= limit && strings.IndexFunc(text, unicode.IsControl) < 0
}

func parseChartContext(body M, lang core.Language) (string, error) {
	raw, present := body["chartContext"]
	if !present {
		return "", nil
	}
	invalid := &chartContextError{}
	chart, ok := raw.(map[string]any)
	if !ok {
		return "", invalid
	}
	symbol, valid := chartText(chart["symbol"], 41)
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if !valid || !researchSymbol.MatchString(symbol) {
		return "", invalid
	}
	interval, ok := chart["interval"].(string)
	if !ok || !chartInterval.MatchString(interval) {
		return "", invalid
	}
	visible, ok := chart["visibleRange"].(map[string]any)
	if !ok {
		return "", invalid
	}
	from, a := numeric(visible["from"])
	to, b := numeric(visible["to"])
	if !a || !b || from < 0 || to > 4102444800 || from >= to || math.Trunc(from) != from || math.Trunc(to) != to {
		return "", invalid
	}
	indicators := []string{}
	if raw, present := chart["indicators"]; present {
		items, ok := raw.([]any)
		if !ok || len(items) > 12 {
			return "", invalid
		}
		for _, item := range items {
			text, ok := chartText(item, 40)
			if !ok {
				return "", invalid
			}
			indicators = append(indicators, text)
		}
	}
	levels := []string{}
	if raw, present := chart["levels"]; present {
		items, ok := raw.([]any)
		if !ok || len(items) > 12 {
			return "", invalid
		}
		for _, item := range items {
			level, ok := item.(map[string]any)
			if !ok {
				return "", invalid
			}
			name, ok := chartText(level["name"], 24)
			price, finite := numeric(level["price"])
			if !ok || !finite {
				return "", invalid
			}
			levels = append(levels, fmt.Sprintf(lang.Text("%s：%g", "%s: %g"), name, price))
		}
	}
	stamp := func(value float64) string {
		return time.Unix(int64(value), 0).In(chartNewYork).Format("2006-01-02 15:04:05 MST")
	}
	block := fmt.Sprintf(lang.Text(
		"图表上下文（用户提供，未经行情源核实；仅供参考）：\n标的：%s\n周期：%s\n可见范围（America/New_York）：%s 至 %s",
		"Chart context (provided by the user, unverified market data, for reference):\nTicker: %s\nInterval: %s\nVisible range (America/New_York): %s to %s",
	), symbol, interval, stamp(from), stamp(to))
	if len(indicators) > 0 {
		block += lang.Text("\n指标：", "\nIndicators: ") + strings.Join(indicators, lang.Text("、", ", "))
	}
	if len(levels) > 0 {
		block += lang.Text("\n价位：", "\nLevels: ") + strings.Join(levels, lang.Text("；", " | "))
	}
	return block, nil
}

func chartErrorCode(err error) string {
	var invalid *chartContextError
	if errors.As(err, &invalid) {
		return "CHART_CONTEXT_INVALID"
	}
	return "INVALID_INPUT"
}

func appendChartMessage(messages []any, block string) []any {
	if block == "" {
		return messages
	}
	out := append([]any{}, messages...)
	return append(out, M{"role": "user", "content": block})
}
