package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSessionBoundaryFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/session-boundaries.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Date string
		Now  time.Time
		Bars []Bar
	}
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, f := range fixtures {
		t.Run(f.Date, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.now = func() time.Time { return f.Now }
			d.pace = func(context.Context) error { return nil }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{"TTEK": f.Bars}})
			}))
			defer server.Close()
			d.dataURL = server.URL
			day, _ := ParseDate(f.Date)
			bars, err := d.delayedSnapshots(context.Background(), []string{"TTEK"}, day)
			b := bars["TTEK"].Daily
			if err != nil || b.Open != 10 || b.High != 14 || b.Low != 9 || b.Close != 13 || b.Volume != 400 || math.Abs(b.VWAP-11) > 1e-12 {
				t.Fatal(b, err)
			}
		})
	}
}

func TestExtendedOnlyMinutesProduceNoDailyEntry(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.pace = func(context.Context) error { return nil }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"bars":{"TTEK":[{"t":"2026-11-11T09:00:00Z","o":10,"h":11,"l":9,"c":10,"v":100,"vw":10}]}}`)
	}))
	defer server.Close()
	d.dataURL = server.URL
	day, _ := ParseDate("2026-11-11")
	bars, err := d.delayedSnapshots(context.Background(), []string{"TTEK"}, day)
	if err != nil || len(bars) != 0 {
		t.Fatal(bars, err)
	}
}

func TestMarketCapCacheWriteFailureKeepsValueAndLogsOnce(t *testing.T) {
	d, _ := dataFixture(t, false)
	var logs bytes.Buffer
	d.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	// Closing the store after the provider succeeds makes the following shared write fail.
	d.finnhub = func(ctx context.Context, path string, q url.Values, out any) error {
		d.app.Cache.Close()
		return json.Unmarshal([]byte(`{"marketCapitalization":400}`), out)
	}
	for i := 0; i < 2; i++ {
		value, err := d.marketCap(context.Background(), "TTEK")
		if err != nil || value == nil || *value != 400e6 {
			t.Fatal(value, err)
		}
	}
	if strings.Count(logs.String(), "scan_market_cap_cache_write_failed") != 1 {
		t.Fatal(logs.String())
	}
}
