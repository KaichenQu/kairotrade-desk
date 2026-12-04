package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func dataFixture(t *testing.T, fallback bool) (*Data, *int) {
	t.Helper()
	count := 0
	var fin map[string]json.RawMessage
	b, _ := os.ReadFile("testdata/finnhub.json")
	if err := json.Unmarshal(b, &fin); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("APCA-API-KEY-ID") != "fixture" || r.Header.Get("APCA-API-SECRET-KEY") != "secret" {
			t.Error("credentials")
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v2/assets":
			if q.Get("status") != "active" || q.Get("asset_class") != "us_equity" {
				t.Error(q)
			}
			b, _ := os.ReadFile("testdata/assets.json")
			w.Write(b)
		case "/v2/stocks/snapshots":
			if q.Get("feed") != "delayed_sip" || q.Get("symbols") != "TTEK" {
				t.Error(q)
			}
			if fallback {
				w.WriteHeader(403)
				return
			}
			b, _ := os.ReadFile("testdata/snapshots.json")
			w.Write(b)
		case "/v2/stocks/bars":
			if q.Get("feed") != "sip" || q.Get("adjustment") != "split" {
				t.Error(q)
			}
			end, _ := time.Parse(time.RFC3339, q.Get("end"))
			if q.Get("timeframe") != "1Min" && end.After(time.Date(2026, 11, 11, 20, 44, 0, 0, time.UTC)) {
				t.Error("future cutoff", end)
			}
			if q.Get("timeframe") == "1Min" {
				raw, _ := os.ReadFile("testdata/minutes.json")
				w.Write(raw)
				return
			}
			raw, _ := os.ReadFile("testdata/ttek-bars.json")
			var bars []Bar
			if err := json.Unmarshal(raw, &bars); err != nil {
				t.Error(err)
			}
			next := ""
			if q.Get("page_token") == "" {
				bars = bars[:15]
				next = "page2"
			} else {
				bars = bars[15:]
			}
			json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{"TTEK": bars}, "next_page_token": next})
		default:
			t.Error(r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	app := &core.App{Env: map[string]string{"APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "secret", "FINNHUB_API_KEY": "fixture"}, Client: server.Client(), Cache: core.NewCache("")}
	t.Cleanup(func() { app.Cache.Close() })
	d := NewData(app, func(ctx context.Context, path string, q url.Values, out any) error {
		key := ""
		switch path {
		case "/stock/symbol":
			count++
			key = "symbols"
			if q.Get("exchange") != "US" {
				t.Error(q)
			}
		case "/stock/profile2":
			key = "profile"
		case "/calendar/earnings":
			key = "earnings"
			if q.Get("to") != "2026-11-18" {
				t.Error(q)
			}
		case "/company-news":
			return json.Unmarshal([]byte(`[{"headline":"one","datetime":1794427200},{"headline":"future","datetime":1999999999}]`), out)
		default:
			return ErrUnavailable
		}
		return json.Unmarshal(fin[key], out)
	})
	d.tradingURL = server.URL
	d.dataURL = server.URL
	d.now = func() time.Time { return time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC) }
	return d, &count
}
func TestDataClientsAndFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprint(fallback), func(t *testing.T) {
			d, count := dataFixture(t, fallback)
			day := d.now()
			r, err := d.Compute(context.Background(), day)
			if err != nil || len(r.Candidates) != 1 || r.Candidates[0].Ticker != "TTEK" || r.Candidates[0].Setup != "A" {
				t.Fatal(r, err)
			}
			want := "delayed_sip"
			if fallback {
				want = "sip"
			}
			if r.Feed != want || len(r.Candidates[0].Flags) == 0 {
				t.Fatal(r)
			}
			if _, err = d.universe(context.Background()); err != nil || *count != 1 {
				t.Fatal(*count, err)
			}
			cap, capErr := d.marketCap(context.Background(), "TTEK")
			if capErr != nil || cap == nil || *cap != 4e8 {
				t.Fatal(cap)
			}
			news, err := d.Headlines(context.Background(), "TTEK", day)
			if err != nil || len(news) != 1 || news[0] != "one" {
				t.Fatal(news, err)
			}
		})
	}
}

// The scan reads the stock list it shares with the daily picks and still screens common stock only.
func TestUniverseScreensCommonStockFromTheSharedList(t *testing.T) {
	d, count := dataFixture(t, false)
	ctx := context.Background()
	for _, tc := range []struct {
		kind string
		want int
	}{{"ADR", 0}, {"Common Stock", 1}} {
		_ = d.app.Cache.SetShared(ctx, "public:finnhub:us-stock-types:v1", map[string]string{"TTEK": tc.kind}, time.Hour)
		assets, err := d.universe(ctx)
		if err != nil || len(assets) != tc.want || *count != 0 {
			t.Fatal(tc.kind, assets, err, *count)
		}
	}
}
func TestDataFailures(t *testing.T) {
	d, _ := dataFixture(t, false)
	ctx := context.Background()
	d.app.Env["APCA_API_KEY_ID"] = ""
	if _, err := d.Compute(ctx, d.now()); err == nil {
		t.Fatal("missing key")
	}
	d.app.Env["APCA_API_KEY_ID"] = "fixture"
	if _, err := d.Compute(ctx, d.now().AddDate(0, 0, 3)); err == nil {
		t.Fatal("weekend")
	}
	d.finnhub = func(context.Context, string, url.Values, any) error { return ErrUnavailable }
	if _, err := d.universe(ctx); err == nil {
		t.Fatal("missing map")
	}
	if cap, err := d.marketCap(ctx, "TTEK"); cap != nil || err == nil {
		t.Fatal("missing cap")
	}
	if _, err := d.earnings(ctx, d.now()); err == nil {
		t.Fatal("earnings unavailable")
	}
	if _, err := d.Headlines(ctx, "TTEK", d.now()); err == nil {
		t.Fatal("news unavailable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "snapshots") {
			w.WriteHeader(403)
			return
		}
		fmt.Fprint(w, `{"bars":{},"next_page_token":"again"}`)
	}))
	defer server.Close()
	d.dataURL = server.URL
	if _, err := d.bars(ctx, "TTEK", d.now(), d.now(), "1Day"); err == nil {
		t.Fatal("repeated token")
	}
	if _, status, err := d.snapshots(ctx, []string{"TTEK"}); status != 403 || err == nil {
		t.Fatal(status, err)
	}
	d.now = func() time.Time { return time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC) }
	if _, err := d.delayedToday(ctx, "TTEK", d.now()); err == nil {
		t.Fatal("before open")
	}
}

func TestMinuteFallbackUsesRegularPricesAndExtendedVolume(t *testing.T) {
	d, _ := dataFixture(t, true)
	d.now = func() time.Time { return time.Date(2026, 11, 11, 21, 20, 0, 0, time.UTC) }
	d.pace = func(context.Context) error { return nil }
	day, err := TradeDate(time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.delayedToday(context.Background(), "TTEK", day)
	if err != nil || b.Volume != 4100000 || b.Open != 38 || b.High != 40.325 || b.Low != 37.08 || b.Close != 40.1 || math.Abs(b.VWAP-(117000000.0+4010000)/3100000) > 1e-12 {
		t.Fatal(b, err)
	}
	result, err := d.Compute(context.Background(), day)
	if err != nil || len(result.Candidates) != 1 || !result.Candidates[0].Input.MinuteAggregate || result.Candidates[0].Flags[0] != "minute_aggregate" {
		t.Fatal(result, err)
	}
}

func TestMinuteFallbackPreservesMissingValues(t *testing.T) {
	for _, mode := range []string{"missing-open", "missing-vwap", "duplicate", "missing-time"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			var data struct {
				Bars map[string][]Bar `json:"bars"`
			}
			raw, _ := os.ReadFile("testdata/minutes.json")
			if err := json.Unmarshal(raw, &data); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing-open":
				data.Bars["TTEK"][1].Open = 0
				data.Bars["TTEK"][1].High = 100
			case "missing-vwap":
				data.Bars["TTEK"][1].VWAP = 0
			case "duplicate":
				data.Bars["TTEK"][1].Time = data.Bars["TTEK"][0].Time
			case "missing-time":
				data.Bars["TTEK"][1].Time = time.Time{}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(data) }))
			defer server.Close()
			d.dataURL = server.URL
			day, _ := TradeDate(d.now())
			bar, err := d.delayedToday(context.Background(), "TTEK", day)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "missing-vwap" {
				if !validBar(bar) || bar.VWAP != 0 {
					t.Fatal("VWAP was filled", bar)
				}
			} else if validBar(bar) {
				t.Fatal("incomplete minute became a valid daily bar", bar)
			}
		})
	}
}

func TestSplitDayRawSnapshotCloseCannotDiscardAdjustedMomentum(t *testing.T) {
	d, _ := dataFixture(t, false)
	original := d.app.Client.Transport
	if original == nil {
		original = http.DefaultTransport
	}
	d.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v2/stocks/snapshots" {
			return original.RoundTrip(r)
		}
		raw, _ := os.ReadFile("testdata/snapshots.json")
		var snapshots map[string]snapshot
		if err := json.Unmarshal(raw, &snapshots); err != nil {
			t.Error(err)
		}
		snap := snapshots["TTEK"]
		snap.Previous.Close = 75.8
		snap.Daily.Open = 40.2
		snapshots["TTEK"] = snap
		raw, _ = json.Marshal(snapshots)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: http.Header{}}, nil
	})
	result, err := d.Compute(context.Background(), d.now())
	if err != nil || len(result.Candidates) != 1 || result.Candidates[0].Setup != "A" || result.Candidates[0].ChangePct < MomentumMinChange {
		t.Fatal("split-day survivor discarded", result, err)
	}
}

func TestCurrentNYDateStillUsesSnapshotsAfterUTCMidnight(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.now = func() time.Time { return time.Date(2026, 11, 12, 0, 30, 0, 0, time.UTC) }
	day, _ := ParseDate("2026-11-11")
	got, err := d.Compute(context.Background(), day)
	if err != nil || got.Feed != "delayed_sip" || len(got.Candidates) != 1 {
		t.Fatal(got, err)
	}
}
