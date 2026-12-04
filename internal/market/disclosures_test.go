package market

import (
	"context"
	"encoding/json"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
)

func TestDisclosureInsightLanguagesPreserveEvidence(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	row := M{"ticker": "NVDA", "actor": "Actor", "action": "buy", "transactionDate": "2026-10-15", "disclosureDate": "2026-10-16", "shares": 10, "pricePerShare": 100, "amountRange": "$1,001 - $15,000", "offexchangeShortVolume": 40, "offexchangeTotalVolume": 100}
	for _, dataset := range []string{"congress", "insiders", "offexchange"} {
		for _, rows := range [][]any{nil, {row}, {M{"ticker": "NVDA", "action": "other", "transactionDate": "2026-10-15"}}} {
			zh := buildDisclosureInsights(dataset, rows, "", now, "zh")
			en := buildDisclosureInsights(dataset, rows, "", now, "en")
			encoded, _ := json.Marshal(en)
			if strings.ContainsFunc(string(encoded), func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				t.Fatal(dataset, string(encoded))
			}
			for _, key := range []string{"summary", "coverage"} {
				a, _ := json.Marshal(zh[key])
				b, _ := json.Marshal(en[key])
				if string(a) != string(b) {
					t.Fatal(dataset, key, zh[key], en[key])
				}
			}
			if zh["sources"] != nil || en["sources"] != nil {
				t.Fatal("unexpected disclosure links")
			}
		}
	}
}

func TestDisclosureInsightEnglishCountsUseSingular(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	one := M{"ticker": "NVDA", "actor": "Actor", "action": "buy", "transactionDate": "2026-10-15", "disclosureDate": "2026-10-16"}
	en := buildDisclosureInsights("congress", []any{one}, "", now, "en")
	if got := str(obj(arr(en["tickers"])[0])["interpretation"]); got != "1 buy and 0 sell transactions involving 1 reporting party." {
		t.Fatal(got)
	}
	encoded, _ := json.Marshal(en["cards"])
	if !strings.Contains(string(encoded), "1 record involving 1 reporting party.") {
		t.Fatal(string(encoded))
	}
	two := M{"ticker": "NVDA", "actor": "Other", "action": "sell", "transactionDate": "2026-10-14", "disclosureDate": "2026-10-16"}
	en = buildDisclosureInsights("congress", []any{one, two}, "", now, "en")
	if got := str(obj(arr(en["tickers"])[0])["interpretation"]); got != "1 buy and 1 sell transactions involving 2 reporting parties." {
		t.Fatal(got)
	}
}

func TestDisclosureRequestLanguageDoesNotChangeSharedCache(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return htmlResponse(congressPage(1), 200), nil
	})
	s.now = func() time.Time { return time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC) }
	s.getDisclosure(context.Background(), disclosureInput{"congress", "", true, "zh"})
	for _, query := range []string{"&lang=en", "&lang=", "", "&lang=zh", "&lang=en", "&lang=unknown"} {
		lang := strings.TrimPrefix(query, "&lang=")
		w := httptest.NewRecorder()
		path := "/api/disclosures?dataset=congress" + query
		s.disclosures(w, httptest.NewRequest("GET", path, nil))
		if lang == "unknown" {
			if w.Code != 400 {
				t.Fatal(w.Code, w.Body.String())
			}
			continue
		}
		var value M
		if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		title := str(obj(arr(obj(value["insights"])["cards"])[0])["title"])
		want := "近30日交易方向"
		if lang != "zh" {
			want = "Transaction direction over 30 days"
		}
		if w.Code != 200 || title != want || calls.Load() != 1 {
			t.Fatal(lang, w.Code, value, calls.Load())
		}
	}
}

func congressPage(count int) string {
	rows := []string{}
	for i := 0; i < count; i++ {
		ticker := "NVDA"
		if i >= 500 {
			ticker = "AAPL"
		}
		rows = append(rows, fmt.Sprintf(`["%s","Company","ST","Purchase","$1,001 - $15,000","Test Representative","House","R","2026-10-16 00:00:00","2026-10-15 00:00:00","-","trade-%d"]`, ticker, i))
	}
	return `<html><script>let recentTradesData = [` + strings.Join(rows, ",") + `];</script></html>`
}
func TestPublicPageLiteralExtractionAndSourceDates(t *testing.T) {
	p, e := parsePublicPage(congressPage(2), "congress")
	if e != nil {
		t.Fatal(e)
	}
	rows := normalizeRows(p.Records, "congress", "")
	if len(rows) != 2 || obj(rows[0])["transactionDate"] != "2026-10-15" || obj(rows[0])["disclosureDate"] != "2026-10-16" || obj(rows[0])["amountRange"] != "$1,001 - $15,000" {
		t.Fatal(rows)
	}
	html := `<script>const recentInsiderTransactionsData = [{rptOwnerName:'Ainscow Robert', officerTitle:'COO', issuerTradingSymbol:'ASPI', transactionCode:'Sale', transactionShares:22500, transactionPricePerShare:2.11, transactionDate:'Oct 14, 2026',fileDate:'Oct 16, 2026 (09:57 PM)'}];</script>`
	p, e = parsePublicPage(html, "insiders")
	if e != nil {
		t.Fatal(e)
	}
	row := obj(normalizeRows(p.Records, "insiders", "")[0])
	if row["action"] != "sell" || row["transactionDate"] != "2026-10-14" || disclosurePeriod(str(row["disclosureTimeLabel"]), core.Chinese) != "09:57 PM（EST）" {
		t.Fatal(row)
	}
	_, e = parsePublicPage(strings.Repeat("x", maxHTMLBytes+1), "congress")
	if e == nil || e.Error() != "SOURCE_TOO_LARGE" {
		t.Fatal(e)
	}
}
func TestDownloadedScriptsNeverExecuteOrAcceptExpressions(t *testing.T) {
	for _, expression := range []string{`(()=>{fetch("https://example.com");return []})()`, `[...[]]`, `[{__proto__:{}}]`, `[{constructor:1}]`, `[{x:fetch("https://example.com")}]`, `[] + dangerous()`, `[{x:undefined}]`, `[,,]`} {
		_, e := parsePublicPage(`<script>let recentTradesData = `+expression+`;</script>`, "congress")
		if e == nil {
			t.Fatal(expression)
		}
	}
	_, e := parsePublicPage(`<script>let recentTradesData=[];</script><script>let recentTradesData=[];</script>`, "congress")
	if e == nil {
		t.Fatal("duplicate data declarations")
	}
	p := literalParser{s: `{safe:'a\'b',unicode:'\u4e2d\u6587',negative:-5,arr:[true,false,null,],}`}
	v, e := p.value(0)
	if e != nil || obj(v)["unicode"] != "中文" || obj(v)["negative"] != float64(-5) {
		t.Fatal(v, e)
	}
}
func TestOffExchangeSSRHasNoInventedDateOrDirection(t *testing.T) {
	html := `<h2>Yesterday</h2><table id="myTable"><thead><tr><th>Stock *</th><th>Short</th><th>Total</th><th>DPI</th></tr></thead><tbody><tr><td><a href="/stock/NVDA">NVDA</a></td><td>40</td><td>100</td><td>0.4</td></tr></tbody></table>`
	p, e := parsePublicPage(html, "offexchange")
	if e != nil {
		t.Fatal(e)
	}
	row := obj(normalizeRows(p.Records, "offexchange", "")[0])
	if row["transactionDate"] != nil || row["sourcePeriod"] != sourcePeriod || row["shortVolumePercent"] != float64(40) {
		t.Fatal(row)
	}
	insight := buildDisclosureInsights("offexchange", []any{row}, "", time.Now(), "zh")
	if obj(insight["summary"])["direction"] != "not_applicable" || obj(insight["window"])["days"] != nil {
		t.Fatal(insight)
	}
	for _, bad := range []string{strings.Replace(html, "<th>Short</th>", "<th>Changed</th>", 1), strings.Replace(html, "Yesterday", "Today", 1)} {
		if _, e := parsePublicPage(bad, "offexchange"); e == nil {
			t.Fatal("schema accepted")
		}
	}
}
func TestDisclosureSharedDatasetCacheAndEntireInsightsBeforeDisplayLimit(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected authorization")
		}
		return htmlResponse(congressPage(600), 200), nil
	})
	s.now = func() time.Time { return time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC) }
	input := disclosureInput{"congress", "", true, "zh"}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := s.getDisclosure(context.Background(), input)
			if v["status"] != "ready" {
				t.Error(v)
			}
		}()
	}
	wg.Wait()
	v := s.getDisclosure(context.Background(), input)
	if calls.Load() != 1 || len(arr(v["rows"])) != 500 || n(obj(v["coverage"])["matchedRows"]) != 600 {
		t.Fatal(calls.Load(), v)
	}
	if n(obj(obj(v["insights"])["summary"])["buyEvents"]) != 600 {
		t.Fatal(v["insights"])
	}
	filtered := s.getDisclosure(context.Background(), disclosureInput{"congress", "AAPL", true, "zh"})
	if len(arr(filtered["rows"])) != 100 || calls.Load() != 1 {
		t.Fatal(filtered)
	}
}
func TestDisclosureHostGapAnd403429CooldownAreShared(t *testing.T) {
	for _, status := range []int{200, 403, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				res := htmlResponse(congressPage(1), status)
				res.Header.Set("Retry-After", "7200")
				return res, nil
			})
			v := s.getDisclosure(context.Background(), disclosureInput{"congress", "", true, "zh"})
			if status == 403 && v["code"] != "SOURCE_ACCESS_REQUIRED" || status == 429 && v["code"] != "SOURCE_RATE_LIMITED" {
				t.Fatal(v)
			}
			if status == 403 && n(v["retryAfterSeconds"]) < 21599 || status == 429 && n(v["retryAfterSeconds"]) < 7199 {
				t.Fatal(v)
			}
			s2 := New(s.app)
			other := s2.getDisclosure(context.Background(), disclosureInput{"insiders", "", true, "zh"})
			if status == 200 && other["code"] != "SOURCE_COOLDOWN" || status == 403 && other["code"] != "SOURCE_ACCESS_REQUIRED" || status == 429 && other["code"] != "SOURCE_RATE_LIMITED" {
				t.Fatal(other)
			}
			if calls.Load() != 1 {
				t.Fatal(calls.Load())
			}
		})
	}
}
func TestDisclosureConditional304PreservesOriginalFetchTime(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("If-None-Match") != `"version"` {
			t.Fatal(r.Header)
		}
		return htmlResponse("", 304), nil
	})
	ctx := context.Background()
	old := time.Now().Add(-14 * time.Hour)
	s.app.Cache.Set(ctx, dataKey("congress"), M{"rows": []any{}, "sourceRows": 0, "at": old.UnixMilli(), "fetchedAt": iso(old), "validatedAt": iso(old)}, retention)
	s.app.Cache.Set(ctx, stateKey("congress"), M{"etag": `"version"`}, retention)
	v := s.getDisclosure(ctx, disclosureInput{"congress", "", true, "zh"})
	if v["status"] != "ready" || v["cached"] != true || v["fetchedAt"] != iso(old) || v["validatedAt"] == v["fetchedAt"] || calls.Load() != 1 {
		t.Fatal(v)
	}
}
func TestDisclosureStaleFailuresAndUncertainLockDoNotRefetch(t *testing.T) {
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return htmlResponse("sensitive provider error", 500), nil
	})
	ctx := context.Background()
	old := time.Now().Add(-14 * time.Hour)
	s.app.Cache.Set(ctx, dataKey("congress"), M{"rows": []any{}, "sourceRows": 0, "at": old.UnixMilli(), "fetchedAt": iso(old)}, retention)
	v := s.getDisclosure(ctx, disclosureInput{"congress", "", false, "zh"})
	if v["status"] != "stale" || calls.Load() != 0 {
		t.Fatal(v)
	}
	v = s.getDisclosure(ctx, disclosureInput{"congress", "", true, "zh"})
	if v["status"] != "stale" || v["fetchedAt"] != iso(old) || v["code"] != "SOURCE_UNAVAILABLE" || n(v["retryAfterSeconds"]) < 299 {
		t.Fatal(v)
	}
	s.getDisclosure(ctx, disclosureInput{"congress", "", true, "zh"})
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	s.app.Cache = core.NewCache("invalid redis configuration")
	defer s.app.Cache.Close()
	v = s.getDisclosure(ctx, disclosureInput{"congress", "", true, "zh"})
	if v["code"] != "CACHE_UNAVAILABLE" || calls.Load() != 1 {
		t.Fatal(v, calls.Load())
	}
}
func TestDisclosureInsightsWindowAndGrossNotNetFlow(t *testing.T) {
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	rows := []any{M{"ticker": "NVDA", "actor": "A", "action": "buy", "transactionDate": "2026-10-01", "disclosureDate": "2026-10-03", "shares": 20, "pricePerShare": 100}, M{"ticker": "NVDA", "actor": "B", "action": "sell", "transactionDate": "2026-10-16", "disclosureDate": "2026-10-17", "shares": 5, "pricePerShare": 100}, M{"ticker": "NVDA", "actor": "C", "action": "buy", "transactionDate": "2026-10-18"}, M{"ticker": "NVDA", "actor": "D", "action": "buy", "transactionDate": "2026-09-01"}, M{"ticker": "NVDA", "actor": "E", "action": "buy"}}
	v := buildDisclosureInsights("insiders", rows, "", now, "zh")
	summary := obj(v["summary"])
	if n(summary["buyGrossValueUSD"]) != 2000 || n(summary["sellGrossValueUSD"]) != 500 || n(summary["valuedEvents"]) != 2 || summary["direction"] != "balanced" {
		t.Fatal(summary)
	}
	coverage := obj(v["coverage"])
	if n(coverage["eligibleRows"]) != 2 || n(coverage["excludedFutureRows"]) != 1 || n(coverage["outsideWindowRows"]) != 1 || n(coverage["missingDateRows"]) != 1 {
		t.Fatal(coverage)
	}
	if summary["medianDisclosureLagDays"] != 1.5 {
		t.Fatal(summary)
	}
}

func TestCapturedPublicPagesOffline(t *testing.T) {
	dir := os.Getenv("KAIRO_TEST_PUBLIC_FIXTURE_DIR")
	if dir == "" {
		t.Skip("optional offline public corpus not configured")
	}
	for dataset := range datasets {
		raw, e := os.ReadFile(filepath.Join(dir, "quiver-"+dataset+"-public.html"))
		if e != nil {
			t.Fatal(e)
		}
		p, e := parsePublicPage(string(raw), dataset)
		if e != nil {
			t.Fatalf("%s: %v", dataset, e)
		}
		rows := normalizeRows(p.Records, dataset, "")
		if len(rows) == 0 {
			t.Fatalf("%s: empty", dataset)
		}
		t.Logf("%s: sourceRows=%d normalized=%d", dataset, p.SourceRows, len(rows))
	}
}

func BenchmarkPublicOffexchange(b *testing.B) {
	page := `<h2>Yesterday</h2><table id="myTable"><thead><tr><th>Stock</th><th>Short</th><th>Total</th><th>DPI</th></tr></thead><tbody>` + strings.Repeat(`<tr><td>NVDA</td><td>1,000</td><td>2,000</td><td>0.5</td></tr>`, 5000) + `</tbody></table>`
	b.ReportAllocs()
	b.SetBytes(int64(len(page)))
	for i := 0; i < b.N; i++ {
		parsed, e := parsePublicPage(page, "offexchange")
		if e != nil || parsed.SourceRows != 5000 {
			b.Fatal(parsed.SourceRows, e)
		}
	}
}

func TestPublicPeriodLabelMustBeVisibleAndStandalone(t *testing.T) {
	table := `<table id="myTable"><thead><tr><th>Stock</th><th>Short</th><th>Total</th><th>DPI</th></tr></thead><tbody><tr><td>NVDA</td><td>1</td><td>2</td><td>0.5</td></tr></tbody></table>`
	for _, prefix := range []string{`<script>const period="Yesterday";</script>`, `<h2>NotYesterday</h2>`} {
		if _, err := parsePublicPage(prefix+table, "offexchange"); err == nil {
			t.Fatal("accepted non-visible or partial period label")
		}
	}
	parsed, err := parsePublicPage(`<h2>Yesterday</h2>`+table, "offexchange")
	if err != nil || parsed.PeriodLabel != sourcePeriod || parsed.SourceRows != 1 {
		t.Fatal(parsed, err)
	}
}

func TestDisclosureColdReservationJoinsLeaderAndWaiterCanCancel(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(entered)
		<-release
		return htmlResponse(congressPage(1), 200), nil
	})
	input := disclosureInput{"congress", "", true, "zh"}
	leader := make(chan M, 1)
	go func() { leader <- s.getDisclosure(context.Background(), input) }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := s.getDisclosure(ctx, input)
	if cancelled["code"] != "SOURCE_TIMEOUT" {
		close(release)
		<-leader
		t.Fatal("cold waiter treated active reservation as cooldown", cancelled)
	}
	follower := make(chan M, 1)
	go func() { follower <- s.getDisclosure(context.Background(), input) }()
	close(release)
	for _, result := range []M{<-leader, <-follower} {
		if result["status"] != "ready" || len(arr(result["rows"])) != 1 {
			t.Fatal(result)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("cold waiters caused duplicate source work", calls.Load())
	}
}

func TestDisclosureColdReservationOwnedByAnotherServiceReportsBusy(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(entered)
		<-release
		return htmlResponse(congressPage(1), 200), nil
	})
	input := disclosureInput{"congress", "", true, "zh"}
	leader := make(chan M, 1)
	go func() { leader <- s.getDisclosure(context.Background(), input) }()
	<-entered
	other := New(s.app)
	busy := other.getDisclosure(context.Background(), input)
	close(release)
	loaded := <-leader
	if busy["code"] != "SOURCE_BUSY" || busy["status"] != "unavailable" {
		t.Fatal(busy)
	}
	if loaded["status"] != "ready" || calls.Load() != 1 {
		t.Fatal(loaded, calls.Load())
	}
	ready := other.getDisclosure(context.Background(), input)
	if ready["status"] != "ready" || ready["fetchedAt"] != loaded["fetchedAt"] {
		t.Fatal(ready)
	}
}
