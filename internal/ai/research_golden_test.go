package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"kairotrade/internal/priceaction"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

// assertGolden writes one compact JSON case per line, so a changed case shows as one changed line.
func assertGolden(t *testing.T, path string, cases map[string]any) {
	t.Helper()
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, name := range names {
		key, _ := json.Marshal(name)
		value, err := json.Marshal(cases[name])
		if err != nil {
			t.Fatal(err)
		}
		buf.WriteString("  " + string(key) + ": " + string(value))
		if i < len(names)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("}\n")
	got := buf.Bytes()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err, "(run with -update to create it)")
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed:\n%s", path, got)
	}
}

// promptData mirrors what collect and collectResearchEvidence hand to researchPrompt.
func promptData(withPriceAction bool, lang core.Language) M {
	bars := candleRows(24)
	data := M{"symbol": "NASDAQ:NVDA", "asOf": "2026-10-24T20:00:00.000Z", "fetchedAt": "2026-10-24T20:05:00.000Z", "cached": false, "currency": "USD", "price": 124, "previousClose": 123, "dailyBars": bars,
		"filings": M{"source": M{"id": "sec"}, "items": []any{M{"form": "10-Q", "date": "2026-10-01"}}, "asOf": "2026-10-01"}}
	data["limitation"] = limitationText(data, lang)
	if withPriceAction {
		pa := priceaction.Analyze(bars, false, lang)
		pa["dataOrigin"], pa["symbol"], pa["interval"], pa["asOf"] = "yahoo_daily", "NASDAQ:NVDA", "1d", "2026-10-24T20:00:00.000Z"
		data["priceAction"] = pa
	}
	return data
}

// marketPromptData mirrors collectMarket at a fixed Monday-session clock.
func marketPromptData(feed fakeMarket, watchlist []string, lang core.Language) M {
	quote := func(context.Context, string) (M, error) {
		return M{"price": 181.2, "previousClose": 178.4, "asOf": "2026-10-26T14:30:00.000Z"}, nil
	}
	block := marketContext{feed: feed, quote: quote, now: time.Date(2026, 10, 26, 14, 35, 0, 0, time.UTC)}.block(core.WithLanguage(context.Background(), lang), watchlist)
	data := M{"symbol": nil, "fetchedAt": "2026-10-24T20:05:00.000Z", "market": block}
	data["limitation"] = limitationText(data, lang)
	return data
}

// Prompt bytes feed the provider and the chat cache; any change re-charges users and shifts model behaviour.
func TestResearchPromptGolden(t *testing.T) {
	cases := map[string]any{}
	for _, lang := range []core.Language{core.Chinese, core.English} {
		for _, pa := range []bool{false, true} {
			input := ResearchInput{Question: lang.Text("这周的关键位置在哪里？", "What are this week’s key levels?"), Symbol: "NASDAQ:NVDA", Lang: string(lang), Provider: "server"}
			system, messages := researchPrompt(input, promptData(pa, lang))
			cases[fmt.Sprintf("default/%s/price-action=%t", lang, pa)] = M{"system": system, "messages": messages}
		}
	}

	system, messages := researchPrompt(ResearchInput{Question: "宏观怎么看", Lang: "zh"}, marketPromptData(fakeMarket{}, nil, core.Chinese))
	cases["no-symbol/zh"] = M{"system": system, "messages": messages}
	last := time.Date(2026, 10, 26, 14, 30, 0, 0, time.UTC)
	spark := map[string]M{}
	for i, index := range marketIndexes {
		spark[index.symbol] = sparkAt(last, 100, 100.5, 101.0+float64(i)/10, 99.8, 100.9)
	}
	for i, sector := range [][2]string{{"XLK"}, {"XLF"}, {"XLE"}, {"XLU"}} {
		spark[sector[0]] = sparkAt(last, 50, 50.0+float64(i)/2)
	}
	for _, lang := range []core.Language{core.Chinese, core.English} {
		question := lang.Text("开盘了 你看看怎么样", "How does the market look after the open?")
		system, messages = researchPrompt(ResearchInput{Question: question, Lang: string(lang)}, marketPromptData(fakeMarket{spark: spark}, []string{"NVDA"}, lang))
		cases["market-context/"+string(lang)] = M{"system": system, "messages": messages}
	}
	chart := chartFixture()
	chart["levels"] = []any{M{"name": "Prior high", "price": 5800.25}}
	input, err := validateResearch(M{"question": "Analyze the chart", "symbol": chart["symbol"], "chartContext": chart}, core.English)
	if err != nil {
		t.Fatal(err)
	}
	system, messages = researchPrompt(input, promptData(false, core.English))
	cases["chart-context/en"] = M{"system": system, "messages": messages}
	assertGolden(t, filepath.Join("testdata", "research_prompt.json"), cases)
}

// sseFrames decodes every data frame of an SSE body; comments and [DONE] are kept as markers.
func sseFrames(t *testing.T, body string) []any {
	t.Helper()
	frames := []any{}
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		switch {
		case block == "":
		case block == "data: [DONE]":
			frames = append(frames, "[DONE]")
		case strings.HasPrefix(block, ":"):
			frames = append(frames, "comment")
		case strings.HasPrefix(block, "data: "):
			var frame M
			if err := json.Unmarshal([]byte(strings.TrimPrefix(block, "data: ")), &frame); err != nil {
				t.Fatal(err, block)
			}
			frames = append(frames, frame)
		default:
			t.Fatalf("unexpected SSE block %q", block)
		}
	}
	return frames
}

var volatileTimes = regexp.MustCompile(`"(fetchedAt|checkedAt)":"[0-9T:.\-Z]+"`)

func normalizedFrames(t *testing.T, body string) []any {
	t.Helper()
	return sseFrames(t, volatileTimes.ReplaceAllString(body, `"$1":"<now>"`))
}

func TestResearchSSEBodyGolden(t *testing.T) {
	bodies := map[string]any{}
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/finance/chart/") {
			return mockResponse(yahooFixture()), nil
		}
		return textStream("结论：观察 120 一线。"), nil
	})
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "symbol": "NASDAQ:NVDA", "agent": "technical", "lang": "zh"}, "alice")
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatal(w.Code, w.Header())
	}
	bodies["technical-success"] = normalizedFrames(t, w.Body.String())
	w = invoke(mux, "POST", "/api/research/run", M{"question": "研究", "agent": "market", "lang": "en"}, "alice")
	bodies["no-symbol-en"] = normalizedFrames(t, w.Body.String())

	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/finance/chart/") {
			return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("down"))}, nil
		}
		return &http.Response{StatusCode: 429, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("slow down"))}, nil
	})
	// The shared calendar fixture is empty; SEC evidence is the only source in this case.
	seedEvidence(t, s, "official-sec-tickers:us", "official-sec-filings:0001045810")
	w = invoke(mux, "POST", "/api/research/run", M{"question": "研究", "symbol": "NVDA", "agent": "fundamental", "lang": "zh"}, "alice")
	bodies["fundamental-quote-down-rate-limited"] = normalizedFrames(t, w.Body.String())
	assertGolden(t, filepath.Join("testdata", "research_sse.json"), bodies)
}

func TestResearchCalendarFixturesInsideEventWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Sub(time.Now()))
		s, _ := newTestService(t, nil)
		evidence, err := market.New(s.app).ResearchEvidence(context.Background(), "calendar", "")
		if err != nil || len(core.Array(evidence["items"])) == 0 {
			t.Fatal("expected an embedded high-impact event in this window", evidence, err)
		}
		TestResearchSSEBodyGolden(t)
		data := M{"price": 124, "limitation": "collect limitation"}
		s.collectResearchEvidence(context.Background(), ResearchInput{Symbol: "NVDA"}, data, func(M) {
			t.Error("empty calendar fixture emitted a source")
		})
		if data["limitation"] != "collect limitation" {
			t.Fatal(data)
		}
	})
}

func TestResearchFailureTable(t *testing.T) {
	status := func(code int) mockTransport {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("private detail"))}, nil
		}
	}
	type scenario struct {
		transport mockTransport
		setup     func(*Service)
	}
	scenarios := map[string]scenario{
		"transport": {transport: func(*http.Request) (*http.Response, error) { return nil, errors.New("network private detail") }},
		"timeout":   {transport: func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }},
		"empty":     {transport: func(*http.Request) (*http.Response, error) { return mockResponse("data: [DONE]\n\n"), nil }},
		"no-usage": {transport: func(*http.Request) (*http.Response, error) {
			return mockResponse("data: " + encode(M{"choices": []any{M{"delta": M{"content": "x"}}}}) + "\n\ndata: [DONE]\n\n"), nil
		}},
		"insufficient-credits": {transport: textStreamTransport, setup: func(s *Service) {
			setQuotaDecision(s.app, func(context.Context, string, bool) (core.CreditDecision, error) {
				return core.CreditDecision{Allowed: false, Balance: 1, Need: 5, BalanceUnits: 100, NeedUnits: 500}, nil
			})
		}},
		"credits-unavailable": {transport: textStreamTransport, setup: func(s *Service) { s.app.ReserveCredits = nil }},
		"accounting-pending": {transport: textStreamTransport, setup: func(s *Service) {
			s.app.FinishMeteredCredits = func(context.Context, string, string, string, int) (core.CreditSettlement, error) {
				return core.CreditSettlement{Settled: false}, nil
			}
		}},
	}
	for _, code := range []int{302, 400, 401, 402, 403, 404, 422, 429, 500, 503} {
		scenarios[fmt.Sprint("http-", code)] = scenario{transport: status(code)}
	}
	table := map[string]any{}
	for name, tc := range scenarios {
		for _, lang := range []string{"zh", "en"} {
			s, mux := newTestService(t, tc.transport)
			if tc.setup != nil {
				tc.setup(s)
			}
			w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "lang": lang}, "alice")
			outcome := []any{}
			for _, frame := range sseFrames(t, w.Body.String()) {
				if m, ok := frame.(M); ok && (m["error"] != nil || m["needCredits"] != nil || m["phase"] == "complete") {
					outcome = append(outcome, m)
				}
			}
			table[name+"/"+lang] = outcome
		}
	}
	for _, lang := range []string{"zh", "en"} {
		s, _ := newTestService(t, nil)
		w := httptest.NewRecorder()
		s.externalResearch(w, httptest.NewRequest("POST", "/api/research/run", nil), ResearchInput{Question: "q", Lang: lang}, "private", func(context.Context, http.ResponseWriter, string, []any, func(string)) error {
			return errors.New("private failure")
		})
		outcome := []any{}
		for _, frame := range sseFrames(t, w.Body.String()) {
			if m, ok := frame.(M); ok && m["error"] != nil {
				outcome = append(outcome, m)
			}
		}
		table["external/"+lang] = outcome
	}
	assertGolden(t, filepath.Join("testdata", "research_failure.json"), table)
}

func textStreamTransport(*http.Request) (*http.Response, error) { return textStream("answer"), nil }

// seedEvidence stores the public snapshots market.ResearchEvidence reads.
func seedEvidence(t *testing.T, s *Service, kinds ...string) {
	t.Helper()
	now := time.Now().UTC()
	slot := now.Truncate(12 * time.Hour).UnixMilli()
	values := map[string]M{
		"news:general":                    {"articles": []any{M{"title": "NVDA headline", "url": "https://news.example/a", "ticker": "NVDA"}}, "fetchedAt": now.UnixMilli()},
		"official-sec-tickers:us":         {"tickers": M{"NVDA": M{"cik": 1045810}}, "fetchedAt": nowISO()},
		"official-sec-filings:0001045810": {"status": "ready", "items": []any{M{"id": "0001045810-26-000001", "form": "10-Q", "date": "2026-10-01"}}, "asOf": "2026-10-01", "fetchedAt": nowISO()},
		"official-macro:us":               {"status": "ready", "items": []any{M{"id": "cpi", "value": 3.1}}, "fetchedAt": nowISO()},
		"official-cot:us":                 {"status": "ready", "items": M{"ES": M{"market": "E-MINI S&P 500", "reports": []any{M{"date": "2026-10-13", "net": 40, "netChange": 15}}}}, "fetchedAt": nowISO()},
	}
	s.app.Env["FINNHUB_API_KEY"], s.app.Env["SEC_USER_AGENT"] = "fixture", "KairoTrade/1.0 (+https://app.example.com)"
	for _, kind := range kinds {
		value := values[kind]
		value["slot"] = slot
		if err := s.app.Cache.SetShared(context.Background(), "public:scheduled:v1:"+kind, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEvidenceLimitationSentence(t *testing.T) {
	for _, tc := range []struct {
		name, symbol string
		price        bool
		seed         []string
		want         string
	}{
		{"fundamental-with-price", "NVDA", true, []string{"official-sec-tickers:us", "official-sec-filings:0001045810"}, "行情可能延迟；申报索引不含财报正文或财务指标；未取得与标的相关的新闻；未取得宏观观测值；未取得期权链或资金流。"},
		{"events-without-price", "NVDA", false, []string{"news:general", "official-sec-tickers:us", "official-sec-filings:0001045810"}, "未取得可验证的标的行情；申报索引不含财报正文或财务指标；新闻仅含标题，未核对报道正文；未取得宏观观测值；未取得期权链或资金流。"},
		{"events-news-only", "NVDA", true, []string{"news:general"}, "行情可能延迟；未取得申报索引；新闻仅含标题，未核对报道正文；未取得宏观观测值；未取得期权链或资金流。"},
		{"macro", "", false, []string{"official-macro:us"}, "未取得可验证的标的行情；未取得申报索引；未取得与标的相关的新闻；宏观数据仅含 CPI 同比及失业率，不含利率；未取得期权链或资金流。"},
		{"market-cot", "CME_MINI:MES1!", true, []string{"official-cot:us"}, "行情可能延迟；未取得申报索引；未取得与标的相关的新闻；未取得宏观观测值；未取得期权链或资金流。"},
		{"nothing-found-keeps-collect-limitation", "NVDA", true, nil, "collect limitation"},
		{"news-without-role", "NVDA", true, []string{"news:general"}, "行情可能延迟；未取得申报索引；新闻仅含标题，未核对报道正文；未取得宏观观测值；未取得期权链或资金流。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestService(t, nil)
			seedEvidence(t, s, tc.seed...)
			data := M{"limitation": "collect limitation"}
			if tc.price {
				data["price"] = 124
			}
			sources := 0
			s.collectResearchEvidence(context.Background(), ResearchInput{Symbol: tc.symbol, Lang: "zh"}, data, func(m M) {
				if m["source"] != nil {
					sources++
				}
			})
			if data["limitation"] != tc.want {
				t.Fatalf("limitation %q, want %q", data["limitation"], tc.want)
			}
			if (tc.want == "collect limitation") != (sources == 0) {
				t.Fatal("source frames", sources)
			}
		})
	}
}

func TestChatCacheKeyStable(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { return textStream("今日要点"), nil })
	w := invoke(mux, "POST", "/api/chat", M{"messages": []any{M{"role": "user", "content": "今日要点"}}, "cacheKey": "daily:2026-10-24:NVDA", "reviewMode": false, "lang": "zh"}, "alice")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "[DONE]") {
		t.Fatal(w.Code, w.Body.String())
	}
	files, err := filepath.Glob(filepath.Join(s.app.Root, "cache", "daily-reads", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	// Recorded from the unmodified handler; a different name means every cached daily read is re-generated and re-charged.
	if got := filepath.Base(files[0]); got != chatCacheKeyGolden {
		t.Fatalf("chat cache file %s, want %s", got, chatCacheKeyGolden)
	}
}

const chatCacheKeyGolden = "v3-e65cfe7b9e9199e95f8bab3a3d44a14c5f212293321dd76ad5861c1d7b093e9d.json"

func TestAnalysisChartGolden(t *testing.T) {
	charts := M{
		"yahoo":  BuildAnalysisChart(candleRows(24), "SSE:600519", "1d", M{"id": "yahoo", "asOf": "2026-10-24T07:00:00.000Z", "fetchedAt": "2026-10-24T07:05:00Z", "verified": true}, core.Chinese),
		"client": BuildAnalysisChart(candleRows(5), "  NVDA  ", "in_5_minute_interval", M{"id": "client-ohlc"}, core.Chinese),
	}
	assertGolden(t, filepath.Join("testdata", "analysis_chart.json"), charts)
}
