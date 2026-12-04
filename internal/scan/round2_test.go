package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestGeneratedSurvivorsAlwaysPassPrefilter(t *testing.T) {
	rng := rand.New(rand.NewSource(235))
	survivors := 0
	for i := 0; i < 10000; i++ {
		price := 0.5 + rng.Float64()*100
		open := price * (0.8 + rng.Float64()*0.4)
		cap := rng.Float64() * 1e9
		sma10 := price * (0.9 + rng.Float64()*0.2)
		sma50 := sma10 * (0.8 + rng.Float64()*0.4)
		sma200 := sma50 * (0.8 + rng.Float64()*0.4)
		in := Input{Ticker: fmt.Sprintf("G%05d", i), Today: Bar{Open: open, High: max(open, price) * (1 + rng.Float64()*0.1), Low: min(open, price) * (0.8 + rng.Float64()*0.2), Close: price, Volume: rng.Float64() * 8e6, VWAP: price * (0.9 + rng.Float64()*0.2)}, PreviousClose: price / (0.8 + rng.Float64()*0.4), AvgVolume: 1e5 + rng.Float64()*2e6, ATR14: price * (0.0001 + rng.Float64()*0.12), SMA10: sma10, SMA50: sma50, SMA200: sma200, MarketCap: &cap}
		if c, _ := Evaluate(in); c != nil {
			survivors++
			if !Prefilter(in.Today) {
				t.Fatal("valid engine survivor lost", in)
			}
		}
	}
	if survivors < 100 {
		t.Fatal("insufficient generated survivors", survivors)
	}
}
func TestCivilDatesAndEveningInstantsAcrossDST(t *testing.T) {
	instant := time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC)
	day, err := DateAt(instant)
	if err != nil || day.Format("2006-01-02") != "2026-11-11" {
		t.Fatal(day, err)
	}
	civil, err := TradeDate(time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC))
	if err != nil || civil.Format("2006-01-02") != "2026-11-12" {
		t.Fatal(civil, err)
	}
	for _, tc := range []struct {
		month time.Month
		day   int
		hours time.Duration
	}{{time.March, 8, 23}, {time.November, 1, 25}} {
		day, err := TradeDate(time.Date(2026, tc.month, tc.day, 0, 0, 0, 0, time.UTC))
		if err != nil || day.AddDate(0, 0, 1).Sub(day) != tc.hours*time.Hour {
			t.Fatal(day, err)
		}
		actual, err := DateAt(day.Add(12 * time.Hour).UTC())
		if err != nil || !actual.Equal(day) {
			t.Fatal(actual, day, err)
		}
	}
}
func TestEarlyCloseUsesRegularPricesAndAllVolume(t *testing.T) {
	d, _ := dataFixture(t, false)
	day, _ := TradeDate(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))
	d.now = func() time.Time { return time.Date(2026, 11, 27, 18, 20, 0, 0, time.UTC) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"bars":{"TTEK":[{"t":"2026-11-27T09:00:00Z","o":8,"h":100,"l":7,"c":9,"v":400,"vw":8},{"t":"2026-11-27T14:30:00Z","o":10,"h":11,"l":9.8,"c":10.5,"v":1000,"vw":10.2},{"t":"2026-11-27T17:59:00Z","o":10.5,"h":12,"l":10.4,"c":11.8,"v":2000,"vw":11.4},{"t":"2026-11-27T18:01:00Z","o":11.8,"h":100,"l":9,"c":99,"v":500,"vw":90},{"t":"2026-11-27T18:04:00Z","o":99,"h":100,"l":98,"c":99,"v":1000,"vw":99}]}}`)
	}))
	defer server.Close()
	d.dataURL = server.URL
	b, err := d.delayedToday(context.Background(), "TTEK", day)
	if err != nil || b.Open != 10 || b.High != 12 || b.Low != 9.8 || b.Close != 11.8 || b.Volume != 3900 || math.Abs(b.VWAP-11) > 1e-12 {
		t.Fatal(b, err)
	}
}
func TestPastDateUsesNativeDailyBar(t *testing.T) {
	d, _ := dataFixture(t, false)
	original := d.app.Client.Transport
	if original == nil {
		original = http.DefaultTransport
	}
	nativeCalls := 0
	d.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "snapshots") || r.URL.Query().Get("timeframe") == "1Min" {
			t.Error("past date used latest/minute data", r.URL)
		}
		if r.URL.Path == "/v2/stocks/bars" && r.URL.Query().Get("start") == "2026-11-11T05:00:00Z" {
			nativeCalls++
			raw, _ := io.ReadAll(strings.NewReader(`{"bars":{"TTEK":[{"t":"2026-11-11T05:00:00Z","o":38,"h":40.325,"l":37.08,"c":40.1,"v":3400000,"vw":39}]}}`))
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		}
		return original.RoundTrip(r)
	})
	d.now = func() time.Time { return time.Date(2026, 11, 12, 21, 0, 0, 0, time.UTC) }
	result, err := d.Compute(context.Background(), time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
	if err != nil || nativeCalls != 1 || result.Feed != "sip" || len(result.Candidates) != 1 || result.Candidates[0].Input.MinuteAggregate || result.Candidates[0].Entry != 40.37 || result.Candidates[0].Stop != 38.49 || result.Candidates[0].Target1 != 44.13 {
		t.Fatal(result, err, nativeCalls)
	}
}
func TestComputeErrorsNeverReturnPartialResults(t *testing.T) {
	for _, mode := range []string{"provider", "canceled", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.pace = func(context.Context) error { return nil }
			d.sleep = func(context.Context, time.Duration) error { return nil }
			original := d.app.Client.Transport
			if original == nil {
				original = http.DefaultTransport
			}
			d.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/v2/stocks/bars" {
					return original.RoundTrip(r)
				}
				bars := []Bar{}
				for i := 0; i < 200; i++ {
					bars = append(bars, Bar{Time: d.now().AddDate(0, 0, i-200), Open: 37.9, High: 38.5, Low: 37, Close: 37.9, Volume: 1e6})
				}
				raw, _ := json.Marshal(map[string]any{"bars": map[string]any{"TTEK": bars}})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: http.Header{}}, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			if mode == "deadline" {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), time.Second)
			}
			defer cancel()
			originalFinn := d.finnhub
			reached := false
			d.finnhub = func(ctx context.Context, path string, q url.Values, out any) error {
				if path != "/stock/profile2" {
					return originalFinn(ctx, path, q, out)
				}
				reached = true
				if mode == "canceled" {
					cancel()
				}
				if mode == "deadline" {
					<-ctx.Done()
				}
				return ErrUnavailable
			}
			result, err := d.Compute(ctx, d.now())
			if !reached || err == nil || len(result.Candidates) != 0 || len(result.Excluded) != 0 || len(result.ExcludedCounts) != 0 || result.Feed != "" || result.Coverage != (Coverage{}) {
				t.Fatal(result, err, reached)
			}
			if mode == "provider" && !errors.Is(err, ErrUnavailable) {
				t.Fatal(err)
			}
			if mode == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if mode == "deadline" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
}

func TestComputeUsesAnEveningInstantAfterDateConversion(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.now = func() time.Time { return time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC) }
	day, err := DateAt(d.now())
	if err != nil {
		t.Fatal(err)
	}
	result, err := d.Compute(context.Background(), day)
	if err != nil || result.Feed != "delayed_sip" || len(result.Candidates) != 1 {
		t.Fatal(result, err)
	}
}
func TestCanceledComputePrefersContextErrorBeforeConfiguration(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.app.Env["APCA_API_KEY_ID"] = ""
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := d.Compute(ctx, d.now())
	if !errors.Is(err, context.Canceled) || len(result.Candidates) != 0 || result.Feed != "" {
		t.Fatal(result, err)
	}
}
