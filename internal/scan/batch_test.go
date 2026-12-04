package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type batchFixtureConfig struct {
	count, every, refuseSnapshot int
	smallCaps                    bool
}
type batchCounts struct{ alpaca, history, minutes, snapshots, profiles, finnhub atomic.Int32 }

func batchFixture(t *testing.T, cfg batchFixtureConfig) (*Data, *batchCounts) {
	t.Helper()
	counts := &batchCounts{}
	assets := []asset{}
	common := []map[string]any{}
	for i := 0; i < cfg.count; i++ {
		symbol := fmt.Sprintf("S%04d", i)
		assets = append(assets, asset{Symbol: symbol, Name: "Fixture", Exchange: "NYSE", Tradable: true, Status: "active", Class: "us_equity"})
		common = append(common, map[string]any{"symbol": symbol, "type": "Common Stock"})
	}
	day, _ := TradeDate(time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counts.alpaca.Add(1)
		q := r.URL.Query()
		symbols := strings.Split(q.Get("symbols"), ",")
		switch r.URL.Path {
		case "/v2/assets":
			json.NewEncoder(w).Encode(assets)
		case "/v2/stocks/snapshots":
			n := int(counts.snapshots.Add(1))
			if n == cfg.refuseSnapshot {
				w.WriteHeader(403)
				return
			}
			out := map[string]snapshot{}
			for _, symbol := range symbols {
				i, _ := strconv.Atoi(symbol[1:])
				volume := 3400000.0
				if i%cfg.every != 0 {
					volume = 499999
				}
				out[symbol] = snapshot{Daily: Bar{Time: day, Open: 12.5, High: 13, Low: 11.8, Close: 12.8, Volume: volume, VWAP: 12.4}, Previous: Bar{Close: 12}}
			}
			json.NewEncoder(w).Encode(out)
		case "/v2/stocks/bars":
			perSymbol := 201
			minute := q.Get("timeframe") == "1Min"
			if minute {
				counts.minutes.Add(1)
				perSymbol = 960
			} else {
				counts.history.Add(1)
				if len(symbols) != HistoryBatchSize {
					t.Error("history not batched", len(symbols))
				}
			}
			if q.Get("limit") != "10000" {
				t.Error(q)
			}
			offset, _ := strconv.Atoi(q.Get("page_token"))
			total := len(symbols) * perSymbol
			end := min(offset+BarsPageSize, total)
			out := map[string][]Bar{}
			for i := offset; i < end; i++ {
				symbol := symbols[i/perSymbol]
				n := i % perSymbol
				var bar Bar
				if minute {
					bar = Bar{Time: day.Add(4*time.Hour + time.Duration(n)*time.Minute), Open: 12.5, High: 13, Low: 11.8, Close: 12.8, Volume: 4000, VWAP: 12.4}
				} else {
					close := 10 + float64(n)/100
					tr := 0.1 + float64(n%4)*0.02
					bar = Bar{Time: day.AddDate(0, 0, n-perSymbol), Open: close, High: close + tr/2, Low: close - tr/2, Close: close, Volume: 1e6}
				}
				out[symbol] = append(out[symbol], bar)
			}
			next := ""
			if end < total {
				next = strconv.Itoa(end)
			}
			json.NewEncoder(w).Encode(map[string]any{"bars": out, "next_page_token": next})
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	app := &core.App{Env: map[string]string{"APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
	t.Cleanup(func() { app.Cache.Close() })
	d := NewData(app, func(_ context.Context, path string, _ url.Values, out any) error {
		counts.finnhub.Add(1)
		var data any
		switch path {
		case "/stock/symbol":
			data = common
		case "/calendar/earnings":
			data = map[string]any{"earningsCalendar": []any{}}
		case "/stock/profile2":
			counts.profiles.Add(1)
			cap := 400.0
			if cfg.smallCaps {
				cap = 100
			}
			data = map[string]any{"marketCapitalization": cap}
		default:
			t.Error(path)
		}
		b, _ := json.Marshal(data)
		return json.Unmarshal(b, out)
	})
	d.tradingURL, d.dataURL = server.URL, server.URL
	d.now = func() time.Time { return day.Add(20*time.Hour + 20*time.Minute) }
	// The assertions add production pacing explicitly; the fixture removes only wall-clock waiting.
	d.pace = func(context.Context) error { return nil }
	return d, counts
}

type batchBounds struct {
	Symbols         int `json:"symbols"`
	FallbackSymbols int `json:"fallbackSymbols"`
	FallbackHistory int `json:"fallbackHistoryPages"`
	All             int `json:"allSurviveRequestBound"`
	Filtered        int `json:"oneInFiftySurvivesRequestBound"`
	Fallback        int `json:"fallbackLastBatchRequestBound"`
	MinutePages     int `json:"fallbackMinutePages"`
	MaxProfiles     int `json:"maxUncachedProfileRequests"`
}

func readBatchBounds(t *testing.T) batchBounds {
	t.Helper()
	raw, err := os.ReadFile("testdata/large-universe.json")
	if err != nil {
		t.Fatal(err)
	}
	var v batchBounds
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestFiveThousandSymbolRequestBound(t *testing.T) {
	bounds := readBatchBounds(t)
	for _, every := range []int{1, 50} {
		t.Run(fmt.Sprint(every), func(t *testing.T) {
			d, count := batchFixture(t, batchFixtureConfig{count: bounds.Symbols, every: every})
			result, err := d.Compute(context.Background(), time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
			bound := bounds.All
			if every == 50 {
				bound = bounds.Filtered
			}
			if err != nil || len(result.Candidates) != 20 || int(count.alpaca.Load()) > bound || count.profiles.Load() != 20 {
				t.Fatal(err, len(result.Candidates), count.alpaca.Load(), count.profiles.Load())
			}
			estimated := time.Duration(count.alpaca.Load())*AlpacaRequestPace + time.Duration(count.finnhub.Load())*1100*time.Millisecond
			if estimated >= ComputeTimeout {
				t.Fatal(estimated)
			}
			t.Logf("symbols=5000 survivorEvery=%d alpaca=%d history=%d finnhub=%d pacing=%s", every, count.alpaca.Load(), count.history.Load(), count.finnhub.Load(), estimated)
		})
	}
}
func TestFallbackAndSmallCapRequestBound(t *testing.T) {
	bounds := readBatchBounds(t)
	// Fail on the last snapshot batch; no history was fetched before the feed decision.
	d, count := batchFixture(t, batchFixtureConfig{count: bounds.FallbackSymbols, every: 1, refuseSnapshot: bounds.FallbackSymbols / SnapshotBatchSize, smallCaps: true})
	result, err := d.Compute(context.Background(), time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
	if err != nil || result.Feed != "sip" || int(count.alpaca.Load()) > bounds.Fallback || int(count.history.Load()) != bounds.FallbackHistory || int(count.minutes.Load()) != bounds.MinutePages || int(count.profiles.Load()) != bounds.MaxProfiles || result.Coverage.MarketCapLookups != MaxMarketCapLookups || result.Coverage.MarketCapSkipped != bounds.FallbackSymbols-MaxMarketCapLookups {
		t.Fatal(err, result.Coverage, count.alpaca.Load(), count.history.Load(), count.minutes.Load(), count.profiles.Load())
	}
	estimated := time.Duration(count.alpaca.Load())*AlpacaRequestPace + time.Duration(count.finnhub.Load())*1100*time.Millisecond
	if estimated >= ComputeTimeout {
		t.Fatal("fallback pacing exceeds source deadline", estimated)
	}
	t.Logf("last-batch fallback alpaca=%d history=%d minutes=%d finnhub=%d pacing=%s capSkipped=%d", count.alpaca.Load(), count.history.Load(), count.minutes.Load(), count.finnhub.Load(), estimated, result.Coverage.MarketCapSkipped)
}
func TestMarketCapCacheIsSharedForTheUTCFetchDay(t *testing.T) {
	d, count := batchFixture(t, batchFixtureConfig{count: 100, every: 1, smallCaps: true})
	for i := 0; i < 2; i++ {
		value, err := d.marketCap(context.Background(), "S0000")
		if err != nil || value == nil || *value != 1e8 {
			t.Fatal(value, err)
		}
	}
	other := NewData(d.app, d.finnhub)
	other.now = d.now
	if _, err := other.marketCap(context.Background(), "S0000"); err != nil || count.profiles.Load() != 1 {
		t.Fatal(err, count.profiles.Load())
	}
	now := d.now()
	other.now = func() time.Time { return now.AddDate(0, 0, 1) }
	if _, err := other.marketCap(context.Background(), "S0000"); err != nil || count.profiles.Load() != 2 {
		t.Fatal(err, count.profiles.Load())
	}
}

func TestFallbackAfterTheSecondSnapshotBatchClearsNativeResults(t *testing.T) {
	assets := []asset{}
	common := []map[string]string{}
	for i := 0; i < 101; i++ {
		symbol := fmt.Sprintf("S%03d", i)
		assets = append(assets, asset{Symbol: symbol, Exchange: "NYSE", Tradable: true, Status: "active", Class: "us_equity"})
		common = append(common, map[string]string{"symbol": symbol, "type": "Common Stock"})
	}
	raw, _ := os.ReadFile("testdata/ttek-bars.json")
	var history []Bar
	if err := json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 11, 5, 0, 0, 0, time.UTC)
	today := Bar{Time: day, Open: 38, High: 40.325, Low: 37.08, Close: 40.1, Volume: 3400000, VWAP: 39}
	snapshots, histories := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		symbols := strings.Split(r.URL.Query().Get("symbols"), ",")
		switch r.URL.Path {
		case "/v2/assets":
			json.NewEncoder(w).Encode(assets)
		case "/v2/stocks/snapshots":
			snapshots++
			if snapshots == 2 {
				w.WriteHeader(403)
				return
			}
			out := map[string]snapshot{}
			for _, s := range symbols {
				out[s] = snapshot{Daily: today, Previous: Bar{Close: 37.9}}
			}
			json.NewEncoder(w).Encode(out)
		case "/v2/stocks/bars":
			out := map[string][]Bar{}
			for _, s := range symbols {
				if r.URL.Query().Get("timeframe") == "1Min" {
					b := today
					b.Time = time.Date(2026, 11, 11, 20, 40, 0, 0, time.UTC)
					out[s] = []Bar{b}
				} else {
					out[s] = history
				}
			}
			if r.URL.Query().Get("timeframe") == "1Day" {
				histories++
			}
			json.NewEncoder(w).Encode(map[string]any{"bars": out})
		}
	}))
	defer server.Close()
	app := &core.App{Env: map[string]string{"APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
	defer app.Cache.Close()
	d := NewData(app, func(_ context.Context, path string, _ url.Values, out any) error {
		var data any
		switch path {
		case "/stock/symbol":
			data = common
		case "/calendar/earnings":
			data = map[string]any{"earningsCalendar": []any{}}
		case "/stock/profile2":
			data = map[string]any{"marketCapitalization": 400}
		}
		raw, _ := json.Marshal(data)
		return json.Unmarshal(raw, out)
	})
	d.tradingURL, d.dataURL = server.URL, server.URL
	d.pace = func(context.Context) error { return nil }
	d.now = func() time.Time { return day.Add(16 * time.Hour) }
	result, err := d.Compute(context.Background(), day)
	if err != nil || result.Feed != "sip" || len(result.Candidates) != 20 || snapshots != 2 || histories != 2 {
		t.Fatal(err, result, snapshots, histories)
	}
	for _, c := range result.Candidates {
		if !c.Input.MinuteAggregate || c.Flags[0] != "minute_aggregate" {
			t.Fatal("native result survived fallback restart", c)
		}
	}
}

func TestMarketCapBudgetStopsBeforeCachedLowerRank(t *testing.T) {
	d, count := batchFixture(t, batchFixtureConfig{count: 100, every: 1, smallCaps: true})
	if err := d.app.Cache.SetShared(context.Background(), d.marketCapKey("S0099"), map[string]any{"value": 400e6}, MarketCapTTL); err != nil {
		t.Fatal(err)
	}
	result, err := d.Compute(context.Background(), time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
	if err != nil || len(result.Candidates) != 0 || result.Coverage.MarketCapSkipped != 60 || count.profiles.Load() != 40 {
		t.Fatal(result, err, count.profiles.Load())
	}
}
