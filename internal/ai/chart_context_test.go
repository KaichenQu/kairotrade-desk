package ai

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func chartFixture() M {
	return M{"symbol": "CME_MINI:MES1!", "interval": "5m", "visibleRange": M{"from": 1792152000, "to": 1792238400}, "indicators": []any{"VWAP", "SMA 20"}, "levels": []any{M{"name": "前日高", "price": 5800.25}}}
}

func TestChartContextValidationAndBounds(t *testing.T) {
	block, err := parseChartContext(M{"chartContext": chartFixture()}, core.Chinese)
	if err != nil || !strings.Contains(block, "图表上下文") || !strings.Contains(block, "2026-10-16 08:00:00 EDT") || !strings.Contains(block, "5800.25") {
		t.Fatal(block, err)
	}
	for _, mutate := range []func(M){
		func(c M) { c["symbol"] = "../SPY" }, func(c M) { c["symbol"] = 12 }, func(c M) { c["interval"] = strings.Repeat("m", 17) }, func(c M) { c["interval"] = "5m\n" },
		func(c M) { delete(c, "visibleRange") }, func(c M) { c["visibleRange"] = M{"from": 1, "to": 1} }, func(c M) { c["visibleRange"] = M{"from": -1, "to": 2} },
		func(c M) { c["visibleRange"] = M{"from": 1, "to": 4102444801.} }, func(c M) { c["visibleRange"] = M{"from": 1.5, "to": 2} }, func(c M) { c["visibleRange"] = M{"from": "1", "to": 2} },
		func(c M) { c["indicators"] = make([]any, 13) }, func(c M) { c["indicators"] = []any{strings.Repeat("界", 41)} }, func(c M) { c["indicators"] = "VWAP" }, func(c M) { c["indicators"] = []any{"bad\ntext"} },
		func(c M) { c["levels"] = make([]any, 13) }, func(c M) { c["levels"] = "x" }, func(c M) { c["levels"] = []any{3} }, func(c M) { c["levels"] = []any{M{"name": strings.Repeat("界", 25), "price": 1}} },
		func(c M) { c["levels"] = []any{M{"name": "x", "price": math.Inf(1)}} }, func(c M) { c["levels"] = []any{M{"name": "x", "price": math.NaN()}} }, func(c M) { c["levels"] = []any{M{"name": "x", "price": "1"}} },
	} {
		c := chartFixture()
		mutate(c)
		if _, err := parseChartContext(M{"chartContext": c}, core.Chinese); err == nil {
			t.Fatal(c)
		}
	}
	for _, raw := range []any{nil, "x", []any{}} {
		if _, err := parseChartContext(M{"chartContext": raw}, core.Chinese); err == nil {
			t.Fatal(raw)
		}
	}
	c := chartFixture()
	delete(c, "indicators")
	delete(c, "levels")
	if _, err := parseChartContext(M{"chartContext": c}, core.Chinese); err != nil {
		t.Fatal(err)
	}
}

func TestChatAndResearchChartPromptsAndCacheBypass(t *testing.T) {
	for _, path := range []string{"/api/chat", "/api/research/run"} {
		t.Run(path, func(t *testing.T) {
			calls := 0
			_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				calls++
				var body M
				_ = json.NewDecoder(r.Body).Decode(&body)
				prompt := encode(body)
				if !strings.Contains(prompt, "Chart context") || !strings.Contains(prompt, "CME_MINI:MES1!") || !strings.Contains(prompt, "America/New_York") || !strings.Contains(prompt, "SMA 20") {
					t.Error(prompt)
				}
				return textStream("图表分析"), nil
			})
			body := M{"question": "研究", "messages": []any{M{"role": "user", "content": "研究"}}, "chartContext": chartFixture(), "cacheKey": "shared-candidate"}
			for i := 0; i < 2; i++ {
				w := invoke(mux, "POST", path, body, "alice")
				if w.Code != 200 || !strings.Contains(w.Body.String(), "图表分析") {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			if calls != 2 {
				t.Fatal("chart response reused", calls)
			}
			body["chartContext"] = M{"symbol": "bad"}
			w := invoke(mux, "POST", path, body, "alice")
			if w.Code != 400 || !strings.Contains(w.Body.String(), "CHART_CONTEXT_INVALID") || calls != 2 {
				t.Fatal(w.Code, w.Body.String(), calls)
			}
		})
	}
}
