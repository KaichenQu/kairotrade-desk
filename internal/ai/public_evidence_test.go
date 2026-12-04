package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestResearchIgnoresLegacyRoleForPublicEvidence(t *testing.T) {
	for _, role := range []string{"market", "technical", "macro", "events"} {
		t.Run(role, func(t *testing.T) {
			var prompt string
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.deepseek.com" {
					return mockResponse(yahooFixture()), nil
				}
				var body M
				_ = json.NewDecoder(r.Body).Decode(&body)
				prompt = encode(body)
				return textStream("已核对证据"), nil
			})
			setTestCalendar(s, M{"source": M{"id": "calendar"}, "status": "partial", "items": []any{M{"summary": "核心CPI", "event": M{"time": "2026-10-24T13:30:00Z", "impact": "high", "source": "ForexFactory"}}}, "warnings": []string{"nextweek unavailable"}})
			for kind, value := range map[string]M{
				"cot": {"status": "ready", "items": M{"ES": M{"market": "E-MINI S&P 500", "reports": []any{M{"date": "2026-10-13", "net": 40, "netChange": 15}}}}, "fetchedAt": nowISO()},
			} {
				if err := s.app.Cache.SetShared(context.Background(), "public:scheduled:v1:official-"+kind+":us", value, time.Hour); err != nil {
					t.Fatal(err)
				}
			}
			w := invoke(mux, "POST", "/api/research/run", M{"question": "核对", "symbol": "CME_MINI:MES1!", "agent": role, "lang": "zh"}, "alice")
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			if !strings.Contains(prompt, "非商业净头寸 40，周变化 +15") || strings.Contains(w.Body.String(), "CFTC Commitments of Traders") || !strings.Contains(prompt, "核心CPI") || !strings.Contains(prompt, "nextweek unavailable") {
				t.Fatal(prompt, w.Body.String())
			}
		})
	}
}

func TestResearchKeepsClassShareSymbolForNewsAndSEC(t *testing.T) {
	for _, symbol := range []string{"BRK.B", "NYSE:BRK.B"} {
		t.Run(symbol, func(t *testing.T) {
			quotes := 0
			s, _ := newTestService(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "query1.finance.yahoo.com" || r.URL.Path != "/v8/finance/chart/BRK-B" {
					t.Fatal("unexpected quote URL", r.URL)
				}
				quotes++
				return mockResponse(yahooFixture()), nil
			})
			s.app.Env["FINNHUB_API_KEY"], s.app.Env["SEC_USER_AGENT"] = "fixture", "KairoTrade/1.0 (+https://app.example.com)"
			news := M{"articles": []any{
				M{"title": "Class share news", "ticker": "BRK.B", "url": "https://news.example/class-share"},
				M{"title": "Yahoo spelling only", "ticker": "BRK-B", "url": "https://news.example/wrong"},
			}}
			if err := s.app.Cache.SetShared(context.Background(), "public:scheduled:v1:news:general", news, time.Hour); err != nil {
				t.Fatal(err)
			}
			ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
			input := ResearchInput{Symbol: symbol}
			data, err := s.collect(ctx, input, func(M) {})
			if err != nil || quotes != 1 || data["symbol"] != symbol {
				t.Fatal("quote collection", quotes, data, err)
			}
			s.collectResearchEvidence(ctx, input, data, func(M) {})
			items := core.Array(core.Object(data["news"])["items"])
			if len(items) != 1 || core.Object(items[0])["title"] != "Class share news" {
				t.Fatal("news used Yahoo spelling", data)
			}
			var registered []string
			if ok, err := s.app.Cache.Get(ctx, "public:scheduled:v1:registry:official-sec", &registered); err != nil || !ok || len(registered) != 1 || registered[0] != "BRK.B" {
				t.Fatal("SEC symbol changed", registered, err)
			}
		})
	}
}
