package ai

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestDefaultResearchKeepsPublicEvidenceAndPriceAction(t *testing.T) {
	for _, symbol := range []string{"NVDA", "CME_MINI:MES1!"} {
		t.Run(symbol, func(t *testing.T) {
			var prompt string
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.deepseek.com" {
					return mockResponse(yahooFixture()), nil
				}
				var body M
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				prompt = encode(body)
				return textStream("已核对可用资料。"), nil
			})
			seedEvidence(t, s, "news:general", "official-sec-tickers:us", "official-sec-filings:0001045810", "official-macro:us", "official-cot:us")
			setTestCalendar(s, M{"source": M{"id": "calendar"}, "status": "ready", "items": []any{M{"summary": "核心CPI", "event": M{"time": "2026-10-24T13:30:00Z", "impact": "high", "source": "ForexFactory"}}}})
			w := invoke(mux, "POST", "/api/research/run", M{"question": "核对公开资料与价格结构", "symbol": symbol, "lang": "zh"}, "alice")
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "[DONE]") {
				t.Fatal(w.Code, w.Body.String())
			}
			for _, field := range []string{`\"priceAction\"`, `\"macro\"`, `\"calendar\"`} {
				if !strings.Contains(prompt, field) {
					t.Errorf("default research omitted %s: %s", field, prompt)
				}
			}
			if symbol == "NVDA" {
				for _, evidence := range []string{`\"filings\"`, `NVDA headline`, `10-Q`} {
					if !strings.Contains(prompt, evidence) {
						t.Errorf("default research omitted %s: %s", evidence, prompt)
					}
				}
			} else if !strings.Contains(prompt, "非商业净头寸 40，周变化 +15") {
				t.Fatal("default futures research omitted COT", prompt)
			}
		})
	}
}
