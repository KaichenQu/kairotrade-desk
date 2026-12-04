package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

// physicalCacheKey mirrors core.cacheKey: renaming a logical key changes this hash and orphans stored snapshots.
func physicalCacheKey(logical string) string {
	sum := sha256.Sum256([]byte(logical))
	return "kairotrade:cache:v1:" + hex.EncodeToString(sum[:])
}

// scheduledFixture answers every upstream the scheduled sync contacts and records the requests in order.
func scheduledFixture(t *testing.T, redis *miniredis.Miniredis) (*Service, func() []string) {
	t.Helper()
	var mu sync.Mutex
	requests := []string{}
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.String())
		mu.Unlock()
		// The SEC request slot is a 250 ms shared lease; miniredis only expires it on FastForward.
		redis.FastForward(300 * time.Millisecond)
		switch r.URL.Host {
		case "publicreporting.cftc.gov":
			return jsonResponse(cotFixture()), nil
		case "nfs.faireconomy.media":
			return jsonResponse(calendarFixture()), nil
		case "api.bls.gov":
			return jsonResponse(macroFixture()), nil
		case "www.sec.gov":
			if strings.Contains(r.URL.Path, "/Archives/") {
				data, _ := filingFixture(t)
				if strings.Contains(r.URL.Path, "/320193/") {
					data = []byte(strings.ReplaceAll(string(data), "0001045810", "0000320193"))
				}
				return htmlResponse(string(data), 200), nil
			}
			return jsonResponse(M{"0": secTicker{CIK: 1045810, Ticker: "NVDA", Title: "NVIDIA CORP"}, "1": secTicker{CIK: 320193, Ticker: "AAPL", Title: "Apple Inc."}}), nil
		case "data.sec.gov":
			return jsonResponse(secFixture()), nil
		case "query1.finance.yahoo.com":
			if strings.Contains(r.URL.Path, "/spark") {
				ticker := r.URL.Query().Get("symbols")
				values := M{}
				for _, symbol := range strings.Split(ticker, ",") {
					values[symbol] = M{"timestamp": []any{1}, "close": []any{100}}
				}
				return jsonResponse(values), nil
			}
			if r.URL.Query().Get("range") == "1d" {
				return jsonResponse(quoteValue()), nil
			}
			return jsonResponse(yahooBars()), nil
		case "finnhub.io":
			redis.FastForward(2 * time.Second)
			if r.URL.Path == "/api/v1/stock/recommendation" {
				return jsonResponse(analystFixture(t)), nil
			}
			return htmlResponse("unavailable", 500), nil
		case "127.0.0.1:8001":
			return jsonResponse(M{"bars": []any{M{"time": "2026-10-17T00:00:00.000Z", "open": 100, "high": 102, "low": 99, "close": 101, "volume": 1000}}}), nil
		}
		t.Errorf("unexpected upstream %s", r.URL)
		return nil, errors.New("unexpected upstream")
	})
	cache := core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { cache.Close() })
	s := New(&core.App{Root: t.TempDir(), Env: map[string]string{"SEC_USER_AGENT": "KairoTrade/1.0 (+https://app.example.com)", "FINNHUB_API_KEY": "fixture", "OHLCV_FEED_INTERVAL": "1ns"}, Cache: cache, Client: &http.Client{Transport: transport}})
	s.now = func() time.Time { return time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC) }
	return s, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), requests...)
	}
}

type scheduledItem struct {
	kind, id  string
	retention time.Duration
	snapshot  bool
}

func TestScheduledPublicOrderKeysRetention(t *testing.T) {
	redis := miniredis.RunT(t)
	s, requests := scheduledFixture(t, redis)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	// Registry entries exercise dedupe against defaults and the id validation of each source.
	s.registerPublic(ctx, "official-sec", []string{"NVDA"}, 50)
	s.registerPublic(ctx, "official-sec", []string{"AAPL"}, 50)
	s.registerPublic(ctx, "official-sec", []string{"MSFT"}, 50)
	s.registerPublic(ctx, "quote", []string{"AAPL"}, 50)
	s.registerPublic(ctx, "quote", []string{"XLK"}, 50)
	s.registerPublic(ctx, "spark", []string{"AAPL:5d"}, 50)
	s.registerPublic(ctx, "spark", []string{"AAPL:1d"}, 50)
	s.registerPublic(ctx, "spark", []string{"bad"}, 50)
	s.registerPublic(ctx, "bars", []string{"US:AAPL:1d"}, 30)
	s.registerPublic(ctx, "bars", []string{"X:Y"}, 30)
	before := len(redis.Keys())
	s.refreshScheduledPublic(ctx)
	s.refreshScheduledPublic(ctx)

	cot := "GET https://publicreporting.cftc.gov/resource/6dca-aqww.json?%24limit=24&%24order=report_date_as_yyyy_mm_dd+DESC&%24where=cftc_contract_market_code+in%28%2713874A%27%2C%27209742%27%29"
	want := []string{
		"GET https://finnhub.io/api/v1/news?category=general",
		"GET https://finnhub.io/api/v1/news?category=forex",
		"GET https://finnhub.io/api/v1/news?category=crypto",
		"GET https://finnhub.io/api/v1/news?category=merger",
		"GET https://query1.finance.yahoo.com/v8/finance/spark?symbols=DIA%2CIWM%2CMCL%3DF%2CMES%3DF%2CMGC%3DF%2CMNQ%3DF%2CNVDA%2CQQQ%2CRSP%2CSPY%2CVTI%2CXLB%2CXLE%2CXLF%2CXLI%2CXLK%2CXLP%2CXLU%2CXLV%2CXLY&range=1d&interval=5m",
	}
	// The registered AAPL:1d follows the ETFs, then the remaining leaders. Each batch of 20 is sorted.
	intraday := []string{"XLRE", "XLC", "AAPL"}
	newLeaders := []string{}
	for _, ticker := range leaderTickers() {
		if ticker != "NVDA" && ticker != "AAPL" {
			intraday = append(intraday, ticker)
		}
		if ticker != "NVDA" && ticker != "AAPL" {
			newLeaders = append(newLeaders, ticker)
		}
	}
	for start := 0; start < len(intraday); start += 20 {
		batch := slices.Clone(intraday[start:min(start+20, len(intraday))])
		sort.Strings(batch)
		want = append(want, "GET https://query1.finance.yahoo.com/v8/finance/spark?symbols="+url.QueryEscape(strings.Join(batch, ","))+"&range=1d&interval=5m")
	}
	want = append(want,
		cot,
		"GET https://nfs.faireconomy.media/ff_calendar_thisweek.json",
		"GET https://nfs.faireconomy.media/ff_calendar_nextweek.json",
		"POST https://api.bls.gov/publicAPI/v1/timeseries/data/",
		"GET https://www.sec.gov/files/company_tickers.json",
		"GET https://data.sec.gov/submissions/CIK0001045810.json",
		"GET https://data.sec.gov/submissions/CIK0000320193.json",
	)
	quoteTickers := append([]string{"NVDA", "SPY", "^VIX", "^VIX9D", "^VIX3M", "^VVIX", "AAPL", "XLK", "XLF", "XLV", "XLY", "XLP", "XLE", "XLI", "XLB", "XLU", "XLRE", "XLC"}, newLeaders...)
	extraTileQuotes := []string{}
	for _, ticker := range tileQuoteUniverse {
		if !slices.Contains(quoteTickers, ticker) {
			quoteTickers = append(quoteTickers, ticker)
			extraTileQuotes = append(extraTileQuotes, ticker)
		}
	}
	for _, ticker := range quoteTickers {
		want = append(want, "GET https://query1.finance.yahoo.com/v8/finance/chart/"+url.PathEscape(ticker)+"?range=1d&interval=1d")
	}
	want = append(want,
		"GET https://query1.finance.yahoo.com/v8/finance/spark?symbols=NVDA&range=1mo&interval=1d",
		"GET https://query1.finance.yahoo.com/v8/finance/spark?symbols=SPY&range=1mo&interval=1d",
	)
	for _, sector := range sectors {
		want = append(want, "GET https://query1.finance.yahoo.com/v8/finance/spark?symbols="+sector.ticker+"&range=1mo&interval=1d")
	}
	want = append(want,
		"GET https://query1.finance.yahoo.com/v8/finance/spark?symbols=AAPL&range=5d&interval=1d",
		"GET http://127.0.0.1:8001/history?exchange=NASDAQ&interval=1d&n_bars=300&symbol=NVDA",
		"GET https://www.sec.gov/Archives/edgar/data/1045810/000104581026000006/report.htm",
		"GET https://www.sec.gov/Archives/edgar/data/1045810/000104581026000003/report.htm",
		"GET https://finnhub.io/api/v1/stock/recommendation?symbol=NVDA",
	)
	feedAt := slices.Index(want, "GET http://127.0.0.1:8001/history?exchange=NASDAQ&interval=1d&n_bars=300&symbol=NVDA") + 1
	fallbackRequests := []string{}
	for _, root := range futuresSeries {
		parts := strings.Split(root, ":")
		for _, tf := range storedTimeframes {
			values := url.Values{"exchange": {parts[0]}, "interval": {tf}, "n_bars": {"1000"}, "symbol": {parts[1]}}
			fallbackRequests = append(fallbackRequests, "GET http://127.0.0.1:8001/history?"+values.Encode())
		}
	}
	want = slices.Insert(want, feedAt, fallbackRequests...)
	if got := requests(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("scheduled request order changed:\n%s", strings.Join(got, "\n"))
	}

	official, public := officialStale, publicSnapshotTTL
	items := []scheduledItem{
		{"official-cot", "us", official, true},
		{"official-calendar", "us", official, true},
		{"official-macro", "us", official, true},
		{"official-sec-tickers", "us", official, true},
		{"official-sec-filings", "0001045810", official, true},
		{"official-sec-filings", "0000320193", official, true},
		{"official-sec-form4", "0001045810", official, true},
		{"official-sec-form4", "0000320193", official, true},
		{"analyst", "NVDA", public, true},
	}
	for _, ticker := range quoteTickers {
		items = append(items, scheduledItem{"quote", ticker, public, true})
	}
	items = append(items,
		scheduledItem{"spark", "NVDA:1mo", public, true},
		scheduledItem{"spark", "SPY:1mo", public, true},
	)
	for _, sector := range sectors {
		items = append(items, scheduledItem{"spark", sector.ticker + ":1mo", public, true})
	}
	items = append(items,
		scheduledItem{"spark", "AAPL:5d", public, true},
		scheduledItem{"news", "general", public, false},
		scheduledItem{"news", "forex", public, false},
		scheduledItem{"news", "crypto", public, false},
		scheduledItem{"news", "merger", public, false},
		scheduledItem{"bars", "NASDAQ:NVDA:1d", public, true},
	)
	for _, root := range futuresSeries {
		for _, tf := range storedTimeframes {
			items = append(items, scheduledItem{"bars", root + ":" + tf, public, true})
		}
	}
	for _, ticker := range append([]string{"NVDA", "SPY", "QQQ", "DIA", "IWM", "VTI", "RSP", "MES=F", "MNQ=F", "MGC=F", "MCL=F", "XLK", "XLF", "XLV", "XLY", "XLP", "XLE", "XLI", "XLB", "XLU", "XLRE", "XLC", "AAPL"}, newLeaders...) {
		items = append(items, scheduledItem{"spark", ticker + ":1d", public, true})
	}
	// Fixture requests advance Redis time; the larger quote universe exceeds a minute.
	elapsed := time.Duration(len(requests())) * 300 * time.Millisecond
	for _, target := range requests() {
		if strings.Contains(target, "finnhub.io") {
			elapsed += 2 * time.Second
		}
	}
	for _, item := range items {
		slot := publicSlot(s.now())
		if item.kind == kindSpark && strings.HasSuffix(item.id, ":1d") {
			slot = publicSlot(s.now(), intradaySparkCadence(s.now()))
		}
		logical := "public:scheduled:v1:" + item.kind + ":" + item.id
		checks := []string{logical + ":attempt"}
		if item.snapshot {
			checks = append(checks, logical)
		} else if redis.Exists(physicalCacheKey(logical)) {
			t.Fatalf("failed source stored a snapshot: %s", logical)
		}
		for _, key := range checks {
			want := item.retention
			if !item.snapshot {
				// A failed source keeps only a short attempt marker so it retries in the same slot.
				want = publicRetryDelay
			}
			ttl := redis.TTL(physicalCacheKey(key))
			if ttl > want || ttl < want-elapsed {
				t.Fatalf("%s retention %s, want %s", key, ttl, want)
			}
		}
		if redis.Exists(physicalCacheKey("lock:" + logical + ":sync")) {
			t.Fatalf("sync lease not released: %s", logical)
		}
		if !item.snapshot {
			continue
		}
		saved := s.publicSnapshot(ctx, item.kind, item.id)
		if int64(n(saved["slot"])) != slot || saved["fetchedAt"] == nil {
			t.Fatalf("%s snapshot envelope %v", logical, saved)
		}
		if item.kind == "bars" && saved["asOf"] == nil {
			t.Fatalf("%s bars snapshot has no asOf", logical)
		}
	}
	if bars := s.publicSnapshot(ctx, "bars", "NASDAQ:NVDA:1d"); bars["asOf"] != "2026-10-17T00:00:00.000Z" || bars["source"] != "TradingView" {
		t.Fatal("bars asOf fill-in changed", bars)
	}
	// Attempt markers, snapshots, accession caches and bounded-provider cursors.
	// Feed request/failure state adds two keys and one seen marker per feed root (four futures and
	// NASDAQ:NVDA); each new leader adds a quote and intraday spark pair.
	// News runs first, so its four 15-second error cooldowns have expired by the time the pass ends.
	// Quote and scheduled-spark resume cursors each add one fixed key with a seven-day TTL.
	// Each added tile quote and monthly sector spark has a snapshot and an attempt marker.
	if added, want := len(redis.Keys())-before, 157+4*len(newLeaders)+2*len(extraTileQuotes)+2*len(sectors); added != want {
		t.Fatalf("scheduled sync wrote %d keys, want %d", added, want)
	}

	for _, kind := range []string{kindQuote, kindSpark} {
		if ttl := redis.TTL(physicalCacheKey(publicKey("cursor", kind))); ttl > publicRegistryTTL || ttl < publicRegistryTTL-time.Minute {
			t.Fatalf("%s cursor retention %s, want %s", kind, ttl, publicRegistryTTL)
		}
	}

	// A second instance in the same slot only reads attempt markers.
	other, otherRequests := scheduledFixture(t, redis)
	other.refreshScheduledPublic(ctx)
	if got := otherRequests(); len(got) != 0 {
		t.Fatal("same-slot refresh contacted upstreams", got)
	}
}

// Readers must use exactly the kinds the scheduler writes; a mismatch silently serves SNAPSHOT_PENDING forever.
func TestPublicKindConstantsMatchReaders(t *testing.T) {
	written := map[string]bool{"official-cot": true, "official-calendar": true, "official-macro": true, "official-sec-tickers": true, "official-sec-filings": true, "official-sec-form4": true, "analyst": true, "quote": true, "spark": true, "news": true, "bars": true}
	registries := map[string]bool{"bars-long": true, "official-sec": true, "analyst": true, "quote": true, "spark": true, "bars": true}
	readers, registers := publicKindArguments(t)
	if len(readers) == 0 || len(registers) == 0 {
		t.Fatal("no public snapshot readers found")
	}
	for _, kind := range readers {
		if !written[kind] {
			t.Errorf("publicSnapshot reads kind %q that no scheduled source writes", kind)
		}
	}
	for _, kind := range registers {
		if !registries[kind] {
			t.Errorf("registerPublic registers kind %q that the scheduler never reads", kind)
		}
	}
}

// publicKindArguments resolves the kind argument of every publicSnapshot and registerPublic call in non-test sources.
func publicKindArguments(t *testing.T) (readers, registers []string) {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	parsed := []*ast.File{}
	consts := map[string]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, file)
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				for i, ident := range value.Names {
					if i < len(value.Values) {
						if lit, ok := value.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							consts[ident.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	resolve := func(expr ast.Expr) string {
		switch v := expr.(type) {
		case *ast.BasicLit:
			text, _ := strconv.Unquote(v.Value)
			return text
		case *ast.Ident:
			if text, ok := consts[v.Name]; ok {
				return text
			}
		}
		t.Errorf("unresolved kind argument at %s", fset.Position(expr.Pos()))
		return ""
	}
	for _, file := range parsed {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch selector.Sel.Name {
			case "publicSnapshot":
				readers = append(readers, resolve(call.Args[1]))
			case "registerPublic":
				registers = append(registers, resolve(call.Args[1]))
			}
			return true
		})
	}
	sort.Strings(readers)
	sort.Strings(registers)
	return readers, registers
}

// providerFor returns the registered provider of one kind, so tests sync exactly what the scheduler syncs.
func providerFor(t *testing.T, s *Service, kind string) Provider {
	t.Helper()
	for _, p := range s.publicProviders() {
		if p.Kind() == kind {
			return p
		}
	}
	t.Fatalf("no provider registered for %q", kind)
	return nil
}

// The registry lists exactly the kinds TestPublicKindConstantsMatchReaders accepts, in today's order.
func TestProviderRegistryOrderAndRetention(t *testing.T) {
	cache := core.NewCache("")
	defer cache.Close()
	s := New(&core.App{Cache: cache})
	got := []string{}
	for _, p := range s.publicProviders() {
		got = append(got, p.Kind()+"="+p.Retention().String())
	}
	want := "spark=72h0m0s official-cot=168h0m0s official-calendar=168h0m0s official-macro=168h0m0s official-sec-tickers=168h0m0s official-sec-filings=168h0m0s quote=72h0m0s spark=72h0m0s news=72h0m0s bars=72h0m0s official-sec-form4=168h0m0s analyst=72h0m0s"
	if strings.Join(got, " ") != want {
		t.Fatal(strings.Join(got, " "))
	}
}
