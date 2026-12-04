package ai

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

func TestIntradayClosedChunksSharedAcrossUsers(t *testing.T) {
	calls, charged := 0, 0
	bars := []any{}
	start := time.Date(2026, 10, 12, 6, 30, 0, 0, pacific())
	for i := 0; i < 18; i++ {
		bars = append(bars, M{"time": start.Add(time.Duration(i) * 5 * time.Minute).Format(time.RFC3339), "open": 100, "high": 102, "low": 99, "close": 101, "volume": 10})
	}
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			return mockResponse(encode(M{"bars": bars})), nil
		}
		calls++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charged++ })
	path := "/api/intraday-signals?lang=zh&symbol=test1!&exchange=cme_mini&day=2026-10-12"
	for i, user := range []string{"first", "second"} {
		// Separate disk directories simulate users arriving on different API instances.
		s.app.Root = t.TempDir()
		w := invoke(mux, "GET", path, nil, user)
		if w.Code != http.StatusOK || calls != 3 || charged != i+1 {
			t.Fatalf("user %d: status=%d calls=%d charges=%d body=%s", i, w.Code, calls, charged, w.Body.String())
		}
		key := "2026-10-12-TEST1_-CME_MINI"
		if hit := readFile(s.cacheFile("intraday-signals-v2", key)); hit == nil || hit["partial"] != true {
			t.Fatal("final shortened session not persisted")
		}
	}
	bars = append(bars, bars[:6]...)
	for i := 18; i < 24; i++ {
		bars[i] = M{"time": start.Add(time.Duration(i) * 5 * time.Minute).Format(time.RFC3339), "open": 100, "high": 102, "low": 99, "close": 101, "volume": 10}
	}
	if _, _, _, err := s.scan(core.WithUser(core.WithLanguage(context.Background(), core.Chinese), core.User{ID: "second"}), "TEST1!", "CME_MINI", "2026-10-12"); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Fatalf("new closed chunk: got %d calls, want 4 total", calls)
	}
	// Anonymous requests may neither fetch nor populate shared output.
	w := invoke(mux, "GET", path, nil, "")
	if w.Code != http.StatusUnauthorized || calls != 4 || charged != 2 {
		t.Fatal(w.Code, calls, charged)
	}
}

func TestIntradayIncompleteChunkIsNeverCached(t *testing.T) {
	calls := 0
	s, _ := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			bars := []any{}
			for i := 0; i < 7; i++ {
				bars = append(bars, M{"time": time.Date(2026, 10, 12, 6, 30+i*5, 0, 0, pacific()).Format(time.RFC3339), "open": 100, "high": 102, "low": 99, "close": 101, "volume": 10})
			}
			return mockResponse(encode(M{"bars": bars})), nil
		}
		calls++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	for i := 0; i < 2; i++ {
		if _, _, _, err := s.scan(core.WithUser(context.Background(), core.User{ID: "u"}), "TEST1!", "CME_MINI", "2026-10-12"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 {
		t.Fatalf("got %d model calls, want 1 cached closed + 2 incomplete", calls)
	}
}

func TestIntradayPartialDayCanRecoverAfterClose(t *testing.T) {
	calls := 0
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		calls++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	setSignalStore(t, s, signalStoreFixture(0, 72, -1, time.Date(2026, 10, 12, 12, 56, 0, 0, pacific())))
	path := "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=cme_mini&day=2026-10-12"
	w := invoke(mux, "GET", path, nil, "u")
	if calls != 12 || !strings.Contains(w.Body.String(), `"partial":true`) {
		t.Fatal(calls, w.Body.String())
	}
	setSignalStore(t, s, signalStoreFixture(0, 78, -1, time.Date(2026, 10, 12, 13, 5, 0, 0, pacific())))
	w = invoke(mux, "GET", path, nil, "u")
	if calls != 13 || strings.Contains(w.Body.String(), `"partial":true`) {
		t.Fatal(calls, w.Body.String())
	}
	if readFile(s.cacheFile("intraday-signals-v2", "2026-10-12-MES1_-CME_MINI")) == nil {
		t.Fatal("canonical final disk key missing")
	}
}

func TestIntradayFormingSnapshotCannotBecomeFinal(t *testing.T) {
	calls := 0
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			t.Fatal("scheduled store bypassed")
		}
		calls++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	series := M{"t": []int64{}, "o": []float64{}, "h": []float64{}, "l": []float64{}, "c": []float64{}, "v": []float64{}, "updatedAt": time.Date(2026, 10, 12, 12, 56, 0, 0, pacific()).Format(time.RFC3339)}
	for i := 0; i < 78; i++ {
		series["t"] = append(series["t"].([]int64), time.Date(2026, 10, 12, 6, 30+i*5, 0, 0, pacific()).Unix())
		for key, value := range map[string]float64{"o": 100, "h": 102, "l": 99, "c": 101, "v": 10} {
			series[key] = append(series[key].([]float64), value)
		}
	}
	key := "ohlcv:v1:CME_MINI:MES1!:5m"
	if err := s.app.Cache.SetShared(context.Background(), key, series, time.Hour); err != nil {
		t.Fatal(err)
	}
	path := "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=CME_MINI&day=2026-10-12"
	w := invoke(mux, "GET", path, nil, "u")
	if calls != 13 || !strings.Contains(w.Body.String(), `"partial":true`) {
		t.Fatal(calls, w.Body.String())
	}
	// The values can be unchanged; only a post-close observation establishes a final chunk.
	series["updatedAt"] = time.Date(2026, 10, 12, 13, 1, 0, 0, pacific()).Format(time.RFC3339)
	if err := s.app.Cache.SetShared(context.Background(), key, series, time.Hour); err != nil {
		t.Fatal(err)
	}
	w = invoke(mux, "GET", path, nil, "u")
	if calls != 14 || strings.Contains(w.Body.String(), `"partial":true`) {
		t.Fatal(calls, w.Body.String())
	}
}

func TestIntradayRetainsLegacyDiskResultAndSharedMarketService(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("legacy disk result fetched upstream")
		return nil, nil
	})
	feed := market.New(s.app)
	if New(s.app, feed).market != feed {
		t.Fatal("shared market service not retained")
	}
	legacy := M{"signals": []any{M{"type": "buy", "reason": "legacy"}}}
	if err := writeFile(s.cacheFile("intraday-signals-v2", "2020-10-12-TEST1_-CME_MINI"), legacy); err != nil {
		t.Fatal(err)
	}
	w := invoke(mux, "GET", "/api/intraday-signals?lang=zh&symbol=test1!&exchange=cme_mini&day=2020-10-12", nil, "u")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "legacy") {
		t.Fatal(w.Code, w.Body.String())
	}
}
