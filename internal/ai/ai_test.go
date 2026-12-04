package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/market"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func newTestService(t *testing.T, transport mockTransport) (*Service, *http.ServeMux) {
	t.Helper()
	knowledge, e := filepath.Abs("../../knowledge/patrol-l1")
	if e != nil {
		t.Fatal(e)
	}
	app := &core.App{Root: t.TempDir(), Env: map[string]string{"KNOWLEDGE_DIR": knowledge, "DEEPSEEK_API_KEY": "fake"}, Client: &http.Client{Transport: transport}, Cache: core.NewCache("")}
	setQuotaDecision(app, func(context.Context, string, bool) (core.CreditDecision, error) {
		return core.CreditDecision{Allowed: true, WithinFree: true}, nil
	})
	app.StartCredits = func(context.Context, string, string) (bool, error) { return true, nil }
	observeSettlement(app, func(context.Context, string, bool, bool) {})
	t.Cleanup(func() { _ = app.Cache.Close() })
	s := New(app)
	setTestCalendar(s, nil)
	if s.knowledgeErr != nil {
		t.Fatal(s.knowledgeErr)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}

// Calendar fixtures keep all AI tests independent of the embedded schedule and wall date.
// The market package tests calendar parsing and event-window selection.
func setTestCalendar(s *Service, evidence M) {
	feed := s.market
	s.market = evidenceProbe{researchMarket: feed, read: func(ctx context.Context, kind, symbol string) (M, error) {
		if kind == "calendar" {
			return evidence, nil
		}
		return feed.ResearchEvidence(ctx, kind, symbol)
	}}
}

// Test adapters let existing provider-contract assertions observe the new lease
// boundary without ever enabling the removed production check/charge fallback.
func setQuotaDecision(app *core.App, decide func(context.Context, string, bool) (core.CreditDecision, error)) {
	app.ReserveCredits = func(ctx context.Context, uid, kind string, maximum int) (core.CreditReservation, error) {
		decision, err := decide(ctx, uid, kind == "fixed" || kind == "metered_question")
		id := "fixture-paid"
		if decision.WithinFree {
			id = "fixture-free"
		}
		if maximum == 0 {
			maximum = 3
		}
		return core.CreditReservation{CreditDecision: decision, ID: id, Maximum: maximum}, err
	}
}
func observeSettlement(app *core.App, observe func(context.Context, string, bool, bool)) {
	finish := func(ctx context.Context, uid, id, outcome string, actual int) (core.CreditSettlement, error) {
		if outcome == "succeeded" {
			observe(ctx, uid, true, id == "fixture-free")
		}
		return core.CreditSettlement{Settled: outcome != "unknown"}, nil
	}
	app.FinishCredits = finish
	app.FinishMeteredCredits = finish
}
func invoke(mux *http.ServeMux, method, path string, body any, user string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(encode(body)))
	r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func textStream(text string) *http.Response {
	return mockResponse("data: " + encode(M{"choices": []any{M{"delta": M{"content": text}}}}) +
		"\n\ndata: " + encode(M{"created": 1792458000, "choices": []any{}, "usage": M{
		"prompt_tokens": 100, "prompt_cache_hit_tokens": 0, "prompt_cache_miss_tokens": 100,
		"completion_tokens": 10}}) + "\n\ndata: [DONE]\n\n")
}
func candleRows(n int) []any {
	bars := []any{}
	for i := 0; i < n; i++ {
		bars = append(bars, M{"time": time.Date(2026, 10, i+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339), "open": 100. + float64(i), "high": 102. + float64(i), "low": 99. + float64(i), "close": 101. + float64(i), "volume": 100})
	}
	return bars
}
func TestResearchValidationAndYahooAliases(t *testing.T) {
	for _, body := range []M{nil, {"question": ""}, {"question": strings.Repeat("字", 2001)}, {"question": "ok", "symbol": 12}, {"question": "ok", "symbol": "../x"}} {
		if _, e := ValidateResearch(body); e == nil {
			t.Fatal(body)
		}
	}
	value, e := ValidateResearch(M{"question": " 分析 ", "symbol": "sse:600519", "agent": "risk"})
	if e != nil || value.Provider != "server" || value.Symbol != "SSE:600519" || market.YahooTicker("", value.Symbol) != "600519.SS" || market.YahooTicker("", "SZSE:000001") != "000001.SZ" {
		t.Fatal(value, e)
	}
}
func TestChartUsesObservedBarsOnly(t *testing.T) {
	bars := candleRows(24)
	chart := BuildAnalysisChart(bars, "NVDA", "1d", M{"id": "client-ohlc"}, core.Chinese)
	if chart == nil || len(core.Array(chart["bars"])) != 24 || len(core.Array(chart["levels"])) != 2 {
		t.Fatal(chart)
	}
	p := core.Object(chart["provenance"])
	if p["verified"] != false || p["delayed"] != nil || p["fetchedAt"] != nil {
		t.Fatal(p)
	}
	if BuildAnalysisChart(bars, "NVDA", "1d", M{"id": "model"}, core.Chinese) != nil {
		t.Fatal("model candles trusted")
	}
	bad := candleRows(24)
	core.Object(bad[5])["high"] = 0
	if BuildAnalysisChart(bad, "NVDA", "1d", M{"id": "yahoo"}, core.Chinese) != nil {
		t.Fatal("bad row dropped")
	}
}
func TestResearchNoConfigurationOrCreditsBeforeSSE(t *testing.T) {
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { t.Fatal("unexpected upstream"); return nil, nil })
	delete(s.app.Env, "DEEPSEEK_API_KEY")
	w := invoke(mux, "POST", "/api/research/run", M{"question": "趋势"}, "u")
	if w.Code != 503 || strings.Contains(w.Header().Get("Content-Type"), "event-stream") {
		t.Fatal(w.Code, w.Body.String())
	}
	s.app.Env["DEEPSEEK_API_KEY"] = "fake"
	setQuotaDecision(s.app, func(context.Context, string, bool) (core.CreditDecision, error) {
		return core.CreditDecision{Allowed: false, Balance: 0, Need: 5}, nil
	})
	w = invoke(mux, "POST", "/api/research/run", M{"question": "趋势"}, "u")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "INSUFFICIENT_CREDITS") || !strings.Contains(w.Body.String(), "needCredits") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestResearchFrameworkNoInventedDataAndCharge(t *testing.T) {
	var requests, charged int
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		requests++
		var body M
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(encode(body), "未取得可验证的大盘行情") {
			t.Error("missing limitation")
		}
		return textStream("中文研究"), nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charged++ })
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究市场", "lang": "zh"}, "owner")
	body := w.Body.String()
	if w.Code != 200 || requests != 1 || charged != 1 || !strings.Contains(body, "大盘行情暂不可用") || strings.Contains(body, "\"chart\"") || !strings.Contains(body, "\"phase\":\"complete\"") || !strings.Contains(body, "[DONE]") {
		t.Fatal(w.Code, body, requests, charged)
	}
}
func TestResearchEmptyUpstreamNotCharged(t *testing.T) {
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { return mockResponse("data: [DONE]\n\n"), nil })
	charged := false
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charged = true })
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究"}, "u")
	if charged || !strings.Contains(w.Body.String(), "UPSTREAM_UNAVAILABLE") {
		t.Fatal(w.Body.String(), charged)
	}
}

func TestExternalResearchFailureCopyDoesNotExposeConnectionDetails(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		s, _ := newTestService(t, nil)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/research/run", nil)
		s.externalResearch(w, r, ResearchInput{Question: "test", Lang: lang}, "private-provider", func(context.Context, http.ResponseWriter, string, []any, func(string)) error {
			return errors.New("private-key balance failure")
		})
		want := "研究服务暂时不可用，请稍后重试。"
		if lang == "en" {
			want = "Research is temporarily unavailable. Please try again later."
		}
		if !strings.Contains(w.Body.String(), `"error":"`+want+`"`) || strings.Contains(w.Body.String(), "private-key") || strings.Contains(w.Body.String(), `"error":"private-provider`) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestResearchReportsSafeModelHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{400, "MODEL_REQUEST_REJECTED"},
		{401, "MODEL_AUTH_FAILED"},
		{402, "MODEL_PROVIDER_BALANCE"},
		{403, "MODEL_ACCESS_DENIED"},
		{404, "MODEL_NOT_FOUND"},
		{422, "MODEL_REQUEST_REJECTED"},
		{429, "MODEL_RATE_LIMITED"},
		{500, "MODEL_UPSTREAM_ERROR"},
		{503, "MODEL_UPSTREAM_ERROR"},
		{302, "UPSTREAM_UNAVAILABLE"},
	} {
		for _, lang := range []string{"zh", "en"} {
			t.Run(fmt.Sprint(tc.status)+"/"+lang, func(t *testing.T) {
				s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.status, Header: make(http.Header),
						Body: io.NopCloser(strings.NewReader("private-provider-detail fake"))}, nil
				})
				charged, released := false, false
				s.app.FinishMeteredCredits = func(_ context.Context, _, _, outcome string, _ int) (core.CreditSettlement, error) {
					charged = charged || outcome == "succeeded"
					released = released || outcome == "failed"
					return core.CreditSettlement{Settled: true}, nil
				}
				w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "lang": lang}, "owner")
				body := w.Body.String()
				message := ""
				for _, line := range strings.Split(body, "\n") {
					if !strings.HasPrefix(line, "data: {") {
						continue
					}
					var event M
					if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
						t.Fatal(err)
					}
					if event["code"] == tc.code {
						message, _ = event["error"].(string)
					}
				}
				if message == "" {
					t.Fatal(body)
				}
				for _, forbidden := range []string{"deepseek", "openai", "provider", "api key", "balance", "密钥", "余额", "服务商"} {
					if strings.Contains(strings.ToLower(message), forbidden) {
						t.Fatal(message)
					}
				}
				if lang == "en" {
					expected := "Research is temporarily unavailable. Please try again later."
					if tc.code == "MODEL_RATE_LIMITED" {
						expected = "Too many research requests. Please try again later."
					}
					if message != expected {
						t.Fatal(message, expected)
					}
				} else if !strings.Contains(message, "请稍后重试") {
					t.Fatal(message)
				}

				if w.Code != 200 || !strings.Contains(body, `"code":"`+tc.code+`"`) ||
					strings.Contains(body, "private-provider-detail") || strings.Contains(body, "fake") || charged || !released {
					t.Fatal(w.Code, body, charged, released)
				}
			})
		}
	}
}

func TestResearchReportsSafeTransportFailureAndTimeout(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"transport", errors.New("network private-transport-detail"), "UPSTREAM_UNAVAILABLE"},
		{"timeout", context.DeadlineExceeded, "RESEARCH_TIMEOUT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, mux := newTestService(t, func(*http.Request) (*http.Response, error) { return nil, tc.err })
			w := invoke(mux, "POST", "/api/research/run", M{"question": "研究"}, "owner")
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, `"code":"`+tc.code+`"`) ||
				strings.Contains(body, "private-transport-detail") {
				t.Fatal(w.Code, body)
			}
		})
	}
}
func yahooFixture() string {
	times, opens, highs, lows, closes, volumes := []any{}, []any{}, []any{}, []any{}, []any{}, []any{}
	for i, raw := range candleRows(24) {
		b := core.Object(raw)
		stamp, _ := dateValue(b["time"])
		times = append(times, stamp)
		opens = append(opens, b["open"])
		highs = append(highs, b["high"])
		lows = append(lows, b["low"])
		closes = append(closes, b["close"])
		if i == 0 {
			volumes = append(volumes, nil)
		} else {
			volumes = append(volumes, 100)
		}
	}
	return encode(M{"chart": M{"result": []any{M{"meta": M{"regularMarketPrice": 124, "regularMarketTime": 1792800000, "currency": "USD", "previousClose": 123}, "timestamp": times, "indicators": M{"quote": []any{M{"open": opens, "high": highs, "low": lows, "close": closes, "volume": volumes}}}}}}})
}
func TestResearchChartAndSourcePrecedeAnalysisAndCachePublicSnapshot(t *testing.T) {
	var quotes atomic.Int32
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/finance/chart/") {
			quotes.Add(1)
			return mockResponse(yahooFixture()), nil
		}
		return textStream("结论"), nil
	})
	for i := 0; i < 2; i++ {
		w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "symbol": "NASDAQ:NVDA", "agent": "technical"}, "u")
		body := w.Body.String()
		chartAt, analysisAt := strings.Index(body, "\"chart\""), strings.Index(body, "\"phase\":\"analysis\"")
		if chartAt < 0 || analysisAt < chartAt || strings.Contains(body, "Yahoo Finance") || strings.Contains(body, "https://finance.yahoo.com") || !strings.Contains(body, "price-action-handbook") || !strings.Contains(body, "\"volume\":null") {
			t.Fatal(body)
		}
	}
	if quotes.Load() != 1 {
		t.Fatal("snapshot not shared", quotes.Load())
	}
}
func TestDailyReadPrivateCacheAndHistoryExclusion(t *testing.T) {
	var calls int
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { calls++; return textStream(fmt.Sprint(calls)), nil })
	body := M{"messages": []any{M{"role": "user", "content": "OHLC"}}, "cacheKey": "NVDA-1d-2026-10-24", "model": "deepseek-flash"}
	for _, user := range []string{"a", "a", "b"} {
		w := invoke(mux, "POST", "/api/chat", body, user)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "[DONE]") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if calls != 2 {
		t.Fatal("cross-owner cache leak or missed reuse", calls)
	}
	s.app.HistoryBlock = func(context.Context, string, string) (string, error) { return "private-owner-history", nil }
	body["useJournal"] = true
	body["symbol"] = "NVDA"
	for i := 0; i < 2; i++ {
		invoke(mux, "POST", "/api/chat", body, "a")
	}
	if calls != 4 {
		t.Fatal("private context cached", calls)
	}
}
func TestChatImageRoutesVisionAndPARejectsSymbolMismatch(t *testing.T) {
	var host string
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		host = r.URL.Host
		return textStream("vision"), nil
	})
	w := invoke(mux, "POST", "/api/chat", M{"messages": []any{M{"role": "user", "content": []any{M{"type": "image", "source": M{"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aU3sAAAAASUVORK5CYII="}}}}}}, "u")
	if host != "api.deepseek.com" || !strings.Contains(w.Body.String(), "vision") {
		t.Fatal(host, w.Body.String())
	}
	w = invoke(mux, "POST", "/api/chat", M{"messages": []any{}, "symbol": "AAPL", "priceAction": M{"symbol": "NVDA", "bars": candleRows(24), "interval": "1d"}}, "u")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "INVALID_PRICE_ACTION") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestChatStructuredChartBeforeText(t *testing.T) {
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) { return textStream("分析"), nil })
	w := invoke(mux, "POST", "/api/chat", M{"messages": []any{M{"role": "user", "content": "分析OHLC"}}, "symbol": "NVDA", "priceAction": M{"symbol": "NVDA", "bars": candleRows(24), "interval": "1d"}}, "u")
	body := w.Body.String()
	if strings.Index(body, "\"chart\"") < 0 || strings.Index(body, "\"chart\"") > strings.Index(body, "\"text\":") {
		t.Fatal(body)
	}
}
func TestMonthlySignalsOnlyReadRequestedManualMonth(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("monthly signals contacted upstream")
		return nil, nil
	})
	s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		t.Fatal("monthly signals reserved credits")
		return core.CreditReservation{}, nil
	}
	for _, month := range []string{"2026-05", "2026-06"} {
		body := M{"symbol": "NVDA", "exchange": "NASDAQ", "month": month, "time": month + "-01T00:00:00Z", "type": "buy", "reason": month}
		if w := invoke(mux, "POST", "/api/ai-signals/record", body, "alice"); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	delete(s.app.Env, "DEEPSEEK_API_KEY")
	s.knowledgeErr = errors.New("unused scan knowledge")
	key := "2026-05-NVDA-NASDAQ"
	if err := writeFile(s.cacheFile("ai-signals-v2", key), M{"signals": []any{M{"reason": "generated marker"}}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		w := invoke(mux, "GET", "/api/ai-signals?symbol=NVDA&exchange=NASDAQ&month=2026-05", nil, "alice")
		var data M
		_ = json.Unmarshal(w.Body.Bytes(), &data)
		if w.Code != 200 || data["month"] != "2026-05" || len(core.Array(data["signals"])) != 1 || strings.Contains(w.Body.String(), "2026-06") || strings.Contains(w.Body.String(), "generated marker") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if cached := readFile(s.cacheFile("ai-signals-v2", key)); core.Object(core.Array(cached["signals"])[0])["reason"] != "generated marker" {
		t.Fatal("monthly GET wrote generated cache", cached)
	}
}
func TestConcurrentManualRecordsSurviveReadModifyWrite(t *testing.T) {
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("manual records must not call model")
		return nil, nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := invoke(mux, "POST", "/api/ai-signals/record", M{"symbol": "NVDA", "exchange": "NASDAQ", "month": "2026-10", "time": fmt.Sprintf("2026-10-%02dT00:00:00Z", i+1), "type": "buy", "reason": "manual"}, "u")
			if w.Code != 200 {
				t.Error(w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()
	data := readFile(s.manualSignalPath("u", "2026-10-NVDA-NASDAQ"))
	if len(core.Array(data["signals"])) != 12 {
		t.Fatal(data)
	}
}

func TestManualSignalsArePrivateAndNeverCompleteGeneratedCache(t *testing.T) {
	var models atomic.Int32
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			return mockResponse(encode(M{"bars": candleRows(31)})), nil
		}
		models.Add(1)
		return mockResponse(encode(M{"choices": []any{M{"message": M{"content": `{"signals":[]}`}}}})), nil
	})
	key := "2026-10-NVDA-NASDAQ"
	// Earlier cache versions may contain untrusted manual entries; never reuse them.
	if err := writeFile(s.cacheFile("ai-signals", key), M{"signals": []any{M{"reason": "legacy marker"}}}); err != nil {
		t.Fatal(err)
	}
	body := M{"symbol": "NVDA", "exchange": "NASDAQ", "month": "2026-10", "time": "2026-10-01T00:00:00Z", "type": "buy", "reason": "owner marker"}
	if w := invoke(mux, "POST", "/api/ai-signals/record", body, "alice"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/api/ai-signals?symbol=NVDA&exchange=NASDAQ&month=2026-10"
	for _, uid := range []string{"bob", "alice", "bob"} {
		w := invoke(mux, "GET", path, nil, uid)
		if w.Code != 200 || strings.Contains(w.Body.String(), "legacy marker") || strings.Contains(w.Body.String(), "owner marker") != (uid == "alice") {
			t.Fatal(uid, w.Code, w.Body.String())
		}
	}
	if models.Load() != 0 {
		t.Fatal("manual read called a model", models.Load())
	}
	if generated := readFile(s.cacheFile("ai-signals-v2", key)); len(core.Array(generated["signals"])) != 0 {
		t.Fatal("private manual entry entered generated cache", generated)
	}
}
func TestIntradayPTSessionAndNoFutureBars(t *testing.T) {
	calls := 0
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			bars := []any{}
			for i := 0; i < 12; i++ {
				bars = append(bars, M{"time": time.Date(2026, 10, 12, 13, i*5, 0, 0, time.UTC).Format(time.RFC3339), "open": 100, "high": 102, "low": 99, "close": 101, "volume": 10})
			}
			return mockResponse(encode(M{"bars": bars})), nil
		}
		calls++
		var body M
		_ = json.NewDecoder(r.Body).Decode(&body)
		user := core.String(core.Object(core.Array(body["messages"])[1])["content"])
		if !strings.Contains(user, "06:30 PT") || !strings.Contains(user, "Evaluate ONLY bars index 6..11") {
			t.Error(user)
		}
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[{\"bar\":5,\"type\":\"buy\"},{\"bar\":11,\"type\":\"sell\"}]}"}}]}`), nil
	})
	for i := 0; i < 2; i++ {
		w := invoke(mux, "GET", "/api/intraday-signals?symbol=TEST1!&exchange=CME_MINI&day=2026-10-12", nil, "u")
		var data M
		_ = json.Unmarshal(w.Body.Bytes(), &data)
		if len(core.Array(data["signals"])) != 1 {
			t.Fatal(w.Body.String())
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestCapabilitiesNoSecretsAndActualHealth(t *testing.T) {
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/health" {
			t.Error(r.URL)
		}
		return mockResponse(`{"status":"ok"}`), nil
	})
	w := invoke(mux, "GET", "/api/research/capabilities", nil, "u")
	if !strings.Contains(w.Body.String(), "available") || strings.Contains(w.Body.String(), "fake") || strings.Contains(w.Body.String(), "apiKey") {
		t.Fatal(w.Body.String())
	}
}

func TestResearchDisconnectChargesOnlyAfterContentWasSent(t *testing.T) {
	testDisconnectSettlement(t, "/api/research/run", `{"question":"研究框架"}`)
}

func TestChatDisconnectChargesOnlyAfterContentWasSent(t *testing.T) {
	testDisconnectSettlement(t, "/api/chat", `{"messages":[{"role":"user","content":"分析"}]}`)
}

// testDisconnectSettlement cancels the client after the model's first frame reached it and
// checks the settlement: refund before content, real usage once the usage event was parsed,
// the reserved maximum when it never arrived.
func testDisconnectSettlement(t *testing.T, path, body string) {
	content := "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"
	// Usage rides on the content chunk, so seeing "partial" proves the usage was parsed.
	withUsage := "data: " + encode(M{"created": 1792458000, "choices": []any{M{"delta": M{"content": "partial"}}}, "usage": M{
		"prompt_tokens": 100, "prompt_cache_hit_tokens": 0, "prompt_cache_miss_tokens": 100, "completion_tokens": 10}}) + "\n\n"
	usageCharge, err := llm.FlashChargeUnits(llm.Usage{Valid: true, PromptTokens: 100, CacheMissTokens: 100, CompletionTokens: 10, Created: 1792458000})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, frame, want string }{
		{"before content refunds", "", "refund"},
		{"after content without usage charges maximum", content, "maximum"},
		{"after usage charges actual", withUsage, "actual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requested, cancelled := make(chan struct{}), make(chan struct{})
			var once sync.Once
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				reader, writer := io.Pipe()
				go func() {
					if tc.frame != "" {
						_, _ = writer.Write([]byte(tc.frame))
					}
					once.Do(func() { close(requested) })
					<-r.Context().Done()
					close(cancelled)
					_ = writer.CloseWithError(r.Context().Err())
				}()
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: reader}, nil
			})
			var mu sync.Mutex
			outcomes, charged, maximum := []string{}, []int{}, 0
			reserve := s.app.ReserveCredits
			s.app.ReserveCredits = func(ctx context.Context, uid, kind string, m int) (core.CreditReservation, error) {
				mu.Lock()
				maximum = m
				mu.Unlock()
				return reserve(ctx, uid, kind, m)
			}
			s.app.FinishMeteredCredits = func(_ context.Context, _, _, outcome string, actual int) (core.CreditSettlement, error) {
				mu.Lock()
				defer mu.Unlock()
				outcomes, charged = append(outcomes, outcome), append(charged, actual)
				return core.CreditSettlement{Settled: true, Charged: actual}, nil
			}
			server := httptest.NewServer(mux)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, "POST", server.URL+path, strings.NewReader(body))
			// Chat sends no headers before its first frame, so Do cannot block the refund case.
			responses := make(chan *http.Response, 1)
			go func() {
				res, e := server.Client().Do(req)
				if e == nil {
					defer res.Body.Close()
				}
				responses <- res
				<-ctx.Done()
			}()
			if tc.frame != "" {
				res := <-responses
				if res == nil {
					t.Fatal("no response")
				}
				scanner := bufio.NewScanner(res.Body)
				found := false
				for scanner.Scan() {
					if strings.Contains(scanner.Text(), "partial") {
						found = true
						break
					}
				}
				if !found {
					t.Fatal("no partial frame")
				}
			} else {
				select {
				case <-requested:
				case <-time.After(time.Second):
					t.Fatal("model was not requested")
				}
			}
			cancel()
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("cancel did not reach model")
			}
			server.Close() // waits for the handler to settle or release
			mu.Lock()
			defer mu.Unlock()
			want := map[string][]any{"refund": {"failed", 0}, "maximum": {"succeeded", maximum}, "actual": {"succeeded", int(usageCharge)}}[tc.want]
			if len(outcomes) != 1 || outcomes[0] != want[0] || charged[0] != want[1] || int64(maximum) <= usageCharge {
				t.Fatal("disconnect settlement", outcomes, charged, maximum, usageCharge)
			}
		})
	}
}
func TestModelTestAndTranslationValidation(t *testing.T) {
	var calls int
	_, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var b M
		_ = json.NewDecoder(r.Body).Decode(&b)
		if core.Number(b["temperature"]) != 0 {
			t.Error("translation must preserve zero temperature")
		}
		return mockResponse(`{"choices":[{"message":{"content":"translated"}}]}`), nil
	})
	for _, test := range []struct {
		path string
		body M
	}{{"/api/chat", M{}}, {"/api/llm-test", M{"baseUrl": "file:///x", "apiKey": "a", "model": "m"}}, {"/api/translate", M{"text": "x"}}} {
		w := invoke(mux, "POST", test.path, test.body, "u")
		if w.Code != 400 {
			t.Fatal(test.path, w.Code)
		}
	}
	if calls != 0 {
		t.Fatal(calls)
	}
	w := invoke(mux, "POST", "/api/translate", M{"text": "**123**", "target": "en"}, "u")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "translated") {
		t.Fatal(w.Code, w.Body.String())
	}
}
