package market

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestSparkObservationStaleIsPerSeries(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC) // Monday noon ET
	s.now = func() time.Time { return now }
	for ticker, observed := range map[string]time.Time{
		"NVDA": now.Add(-5 * time.Minute),
		"QTUM": now.Add(-40 * time.Minute),
	} {
		value := M{ticker: M{"timestamp": []any{observed.Unix()}, "close": []any{100}}, "fetchedAt": iso(now), "slot": publicSlot(now, sparkCadence(now, "1d"))}
		if err := s.store().SetShared(context.Background(), publicKey(kindSpark, ticker+":1d"), value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		symbols   string
		freshOnly bool
	}{
		{"NVDA", true},
		{"QTUM", false},
		{"NVDA,QTUM", false},
	} {
		_, value := request(t, mux, "/api/spark?symbols="+url.QueryEscape(tc.symbols)+"&range=1d")
		if got := obj(value["_snapshot"])["stale"]; got != false {
			t.Fatalf("%s request-wide slot should be fresh: %v", tc.symbols, value)
		}
		if tc.symbols != "QTUM" {
			if got := obj(value["NVDA"])["stale"]; got != false {
				t.Fatalf("%s fresh NVDA contaminated: %v", tc.symbols, value)
			}
		}
		if !tc.freshOnly {
			if got := obj(value["QTUM"])["stale"]; got != true {
				t.Fatalf("%s old QTUM appeared fresh: %v", tc.symbols, value)
			}
		}
	}
}

func TestSparkSeriesStaleIncludesMissedSlot(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 17, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	value := M{"NVDA": M{"timestamp": []any{now.Add(-5 * time.Minute).Unix()}, "close": []any{100}}, "fetchedAt": iso(now), "slot": publicSlot(now, sparkCadence(now, "1d")) - 2*sparkCadence(now, "1d").Milliseconds()}
	if err := s.store().SetShared(context.Background(), publicKey(kindSpark, "NVDA:1d"), value, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, result := request(t, mux, "/api/spark?symbols=NVDA&range=1d")
	if obj(result["_snapshot"])["stale"] != true || obj(result["NVDA"])["stale"] != true {
		t.Fatal(result)
	}
}
