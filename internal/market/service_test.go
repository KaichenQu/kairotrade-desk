package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func jsonResponse(value any) *http.Response {
	b, _ := json.Marshal(value)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}
}
func htmlResponse(body string, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(body))}
}
func testService(t *testing.T, rt roundTripper) (*Service, *http.ServeMux) {
	t.Helper()
	cache := core.NewCache("")
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Root: t.TempDir(), Env: map[string]string{}, Cache: cache, Client: &http.Client{Transport: rt}})
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}
func request(t *testing.T, mux http.Handler, target string) (int, M) {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	var v M
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Body.String(), e)
	}
	return w.Code, v
}
func quoteValue() M {
	return M{"chart": M{"result": []any{M{"meta": M{"regularMarketPrice": 105, "previousClose": 100, "regularMarketTime": 1792180800, "currency": "USD"}}}}}
}
func yahooBars() M {
	return M{"chart": M{"result": []any{M{"meta": M{"instrumentType": "EQUITY", "regularMarketPrice": 102, "regularMarketTime": 3000}, "timestamp": []any{2000, 1000, 3000, nil, 1e20}, "indicators": M{"quote": []any{M{"open": []any{100, 99, nil, 100, 100}, "high": []any{103, 102, nil, 103, 103}, "low": []any{99, 98, nil, 99, 99}, "close": []any{102, 100, nil, 102, 102}, "volume": []any{300, 200, nil, 1, 1}}}}}}}}
}
func TestQuoteAliasesAndHeatmapCoalesce(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(quoteValue()), nil
	})
	if _, cold := request(t, mux, "/api/quotes?symbols=NYSEARCA:XLK,XLK"); len(obj(cold["quotes"])) != 0 || calls.Load() != 0 {
		t.Fatal(cold, calls.Load())
	}
	slot := publicSlot(s.now())
	for _, sector := range sectors {
		ticker := sector.ticker
		s.syncPublicItem(context.Background(), slot, providerFor(t, s, kindQuote), ticker)
	}
	_, quotes := request(t, mux, "/api/quotes?symbols=NYSEARCA:XLK,XLK")
	if len(obj(quotes["quotes"])) != 2 || calls.Load() != 11 {
		t.Fatal(quotes, calls.Load())
	}
	code, heatmap := request(t, mux, "/api/market-heatmap")
	if code != 200 || n(obj(heatmap["coverage"])["available"]) != 11 || calls.Load() != 11 {
		t.Fatal(code, heatmap, calls.Load())
	}
	if b, _ := json.Marshal(heatmap); marketProviderName.Match(b) || strings.Contains(string(b), "http") {
		t.Fatal("provider name or link in heatmap response", string(b))
	}
}
func TestHeatmapMissingNeverMeansZeroAndMarketIsolation(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { t.Fatal("GET fetched upstream"); return nil, nil })
	now := s.now()
	for _, sector := range sectors[2:] {
		s.app.Cache.Set(context.Background(), publicKey("quote", sector.ticker), M{"price": 105, "prevClose": 100, "changePct": 5, "asOf": iso(now), "fetchedAt": iso(now), "currency": "USD", "slot": publicSlot(now)}, publicSnapshotTTL)
	}
	code, heatmap := request(t, mux, "/api/market-heatmap")
	if code != 200 || heatmap["status"] != "partial" || n(obj(heatmap["coverage"])["available"]) != 9 {
		t.Fatal(heatmap)
	}
	for _, raw := range arr(heatmap["sectors"])[:2] {
		if obj(raw)["price"] != nil {
			t.Fatal(raw)
		}
	}
	// Unavailable rows still carry their leaders so the list opens.
	for _, raw := range arr(heatmap["sectors"]) {
		row := obj(raw)
		leaders := arr(row["leaders"])
		if len(leaders) != len(sectorLeaders[str(row["id"])]) || len(leaders) == 0 || str(obj(leaders[0])["symbol"]) == "" || str(obj(leaders[0])["name"]) == "" {
			t.Fatal("leaders", row)
		}
	}
	if first := obj(arr(obj(arr(heatmap["sectors"])[1])["leaders"])[0]); first["symbol"] != "BRK.B" || first["name"] != "Berkshire Hathaway" {
		t.Fatal("financials leader", first)
	}
	code, cn := request(t, mux, "/api/market-heatmap?market=cn")
	if code != 501 || cn["code"] != "MARKET_NOT_CONFIGURED" {
		t.Fatal(code, cn)
	}
	for _, q := range []string{"market=us&market=cn", "market=unknown", "market="} {
		if code, _ := request(t, mux, "/api/market-heatmap?"+q); code != 400 {
			t.Fatal(q, code)
		}
	}
}
func TestHeatmapFailureCooldownAndBoundedStaleTimestamps(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { calls.Add(1); return htmlResponse("offline", 503), nil })
	for i := 0; i < 2; i++ {
		if code, _ := request(t, mux, "/api/market-heatmap"); code != 503 {
			t.Fatal(code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("cold reads fetched", calls.Load())
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	q := M{"price": 105, "prevClose": 100, "changePct": 5, "fetchedAt": iso(now.Add(-13 * time.Hour)), "asOf": iso(now.Add(-24 * time.Hour)), "currency": "USD"}
	if s.sectorRow(sectors[0], q, false, core.English)["status"] != "ready" || s.sectorRow(sectors[0], q, true, core.English)["status"] != "stale" {
		t.Fatal("stale label must follow the slot rule, not the fetch age")
	}
	q["fetchedAt"] = iso(now.Add(-73 * time.Hour))
	if s.sectorRow(sectors[0], q, false, core.English)["price"] != nil {
		t.Fatal("expired quote renewed")
	}
}

// Quotes and the heatmap land each 12 h slot minutes after it opens; the previous slot stays current until then.
var twelveHourChecks = []struct {
	after time.Duration
	stale bool
}{{0, false}, {12*time.Hour + 10*time.Minute, false}, {24*time.Hour + 10*time.Minute, true}}

func TestQuoteFreshnessCombinesSlotsAndCompletedSessions(t *testing.T) {
	start := time.Date(2026, 10, 29, 0, 5, 0, 0, time.UTC)
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		value := quoteValue()
		obj(obj(arr(obj(value["chart"])["result"])[0])["meta"])["regularMarketTime"] = start.Add(-4 * time.Hour).Unix()
		return jsonResponse(value), nil
	})
	s.now = func() time.Time { return start }
	s.syncPublicItem(context.Background(), publicSlot(start), providerFor(t, s, kindQuote), "SPY")
	for _, tc := range twelveHourChecks {
		s.now = func() time.Time { return start.Add(tc.after) }
		_, body := request(t, mux, "/api/quotes?symbols=SPY")
		if quote := obj(obj(body["quotes"])["SPY"]); quote["stale"] != tc.stale {
			t.Fatal("stale after", tc.after, quote)
		}
	}
	// Thursday 11:00 ET: the last completed session remains valid between quote-lane passes.
	s.now = func() time.Time { return start.Add(14*time.Hour + 55*time.Minute) }
	_, body := request(t, mux, "/api/quotes?symbols=SPY")
	if quote := obj(obj(body["quotes"])["SPY"]); quote["stale"] != false {
		t.Fatal("regular-hours quote marked stale from cadence alone", quote)
	}
}

func TestHeatmapStaleOnlyAfterMissedSlot(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { return jsonResponse(quoteValue()), nil })
	start := time.Date(2026, 10, 29, 0, 5, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	for _, sector := range sectors {
		s.syncPublicItem(context.Background(), publicSlot(start), providerFor(t, s, kindQuote), sector.ticker)
	}
	for _, tc := range twelveHourChecks {
		s.now = func() time.Time { return start.Add(tc.after) }
		_, body := request(t, mux, "/api/market-heatmap")
		if body["stale"] != tc.stale || (obj(arr(body["sectors"])[0])["status"] == "stale") != tc.stale {
			t.Fatal("stale after", tc.after, body["status"], body["stale"])
		}
	}
}

func TestInvalidQueriesNeverCallSourceAndSparkBatches(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(M{"AAPL": M{"timestamp": []int{1}, "close": []int{2}}}), nil
	})
	for _, target := range []string{"/api/quotes?symbols=NVDA%3Ftoken=x", "/api/quotes?symbols=A&symbols=B", "/api/spark?range=toString", "/api/bars?symbol=NVDA&exchange=NYSE&interval=bad", "/api/bars?symbol=NVDA&exchange=NYSE&nBars=0"} {
		if code, _ := request(t, mux, target); code != 400 {
			t.Fatal(target, code)
		}
	}
	_, cold := request(t, mux, "/api/spark?symbols=NVDA,AAPL,NVDA")
	if calls.Load() != 0 || len(arr(obj(cold["_snapshot"])["pending"])) != 2 {
		t.Fatal(cold, calls.Load())
	}
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindSpark), "AAPL:1mo")
	_, warm := request(t, mux, "/api/spark?symbols=AAPL")
	if obj(warm["AAPL"]) == nil || calls.Load() != 1 {
		t.Fatal(warm, calls.Load())
	}
}
func TestPicksNewestFileAndImmediateIdentityInvalidation(t *testing.T) {
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) { t.Fatal("unexpected upstream"); return nil, nil })
	dir := filepath.Join(s.app.Root, "data", "picks")
	os.MkdirAll(dir, 0700)
	p := filepath.Join(dir, "Selected-a.json")
	os.WriteFile(p, []byte(`[{"ticker":"NVDA"}]`), 0600)
	_, v := request(t, mux, "/api/picks")
	if obj(arr(v["picks"])[0])["ticker"] != "NVDA" {
		t.Fatal(v)
	}
	os.WriteFile(p, []byte(`[{"ticker":"AAPL"}]`), 0600)
	future := time.Now().Add(time.Second)
	os.Chtimes(p, future, future)
	_, v = request(t, mux, "/api/picks")
	if obj(arr(v["picks"])[0])["ticker"] != "AAPL" {
		t.Fatal(v)
	}
}
func TestDailyFallbackSortsValidBarsAndNeverFabricatesIntraday(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return jsonResponse(yahooBars()), nil })
	result, e := s.dailyFallback(context.Background(), barInput{"NVDA", "US", "1d", 200})
	if e != nil || len(arr(result["bars"])) != 2 || result["source"] != "Yahoo Finance" || result["delayed"] != true {
		t.Fatal(result, e)
	}
	if obj(arr(result["bars"])[0])["time"] != iso(time.Unix(1000, 0)) {
		t.Fatal(result)
	}
	for _, in := range []barInput{{"NVDA", "US", "5m", 200}, {"NVDA", "NASDAQ", "1w", 200}, {"MES1!", "CME_MINI", "1d", 200}, {"GC=F", "NASDAQ", "1d", 200}} {
		if _, e := s.dailyFallback(context.Background(), in); e == nil {
			t.Fatal(in)
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}
func TestDailyBarsReuseLargerWindowsAndMetadata(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(dailyChart(time.Now().Add(-48*time.Hour).Unix(), time.Now().Add(-24*time.Hour).Unix())), nil
	})
	code, cold := request(t, mux, "/api/bars?symbol=NVDA&exchange=US&interval=1d&nBars=20")
	if code != 503 || cold["code"] != "SNAPSHOT_PENDING" || calls.Load() != 0 {
		t.Fatal(code, cold, calls.Load())
	}
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindBars), "US:NVDA:1d")
	code, first := request(t, mux, "/api/bars?symbol=NVDA&exchange=US&interval=in_daily&nBars=20")
	if code != 200 || first["source"] != "Yahoo Finance" || len(arr(first["bars"])) != 2 || first["partial"] != true {
		t.Fatal(code, first)
	}
	code, second := request(t, mux, "/api/bars?symbol=NVDA&exchange=US&interval=1d&nBars=1")
	if code != 200 || len(arr(second["bars"])) != 1 || second["cached"] != true || second["asOf"] != first["asOf"] || calls.Load() != 1 || !strings.Contains(str(second["text"]), "US:NVDA 1d") {
		t.Fatal(second, calls.Load())
	}
}
func TestLiveClientCancellationClosesProvider(t *testing.T) {
	cancelled := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: bar\ndata: {\"bar\":1}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	}))
	defer provider.Close()
	s, mux := testService(t, nil)
	s.app.Client = provider.Client()
	s.app.Env["TV_SERVICE_URL"] = provider.URL
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/live?symbol=NVDA&exchange=NASDAQ&interval=5m", nil)
	res, e := server.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	frame := "event: bar\ndata: {\"bar\":1}\n\n"
	buf := make([]byte, len(frame))
	if _, err := io.ReadFull(res.Body, buf); err != nil || string(buf) != frame {
		cancel()
		res.Body.Close()
		t.Fatalf("unexpected live frame %q: %v", buf, err)
	}
	cancel()
	res.Body.Close()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("upstream live subscription did not cancel")
	}
}
