package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func signalStoreFixture(before, count, skip int, observed time.Time) M {
	start := time.Date(2026, 10, 12, 6, 30, 0, 0, pacific())
	series := M{"t": []int64{}, "o": []float64{}, "h": []float64{}, "l": []float64{}, "c": []float64{}, "v": []float64{}, "updatedAt": observed.Format(time.RFC3339)}
	for i := -before; i < count; i++ {
		if skip >= 0 && i == skip {
			continue
		}
		series["t"] = append(series["t"].([]int64), start.Add(time.Duration(i)*5*time.Minute).Unix())
		for key, value := range map[string]float64{"o": 100, "h": 102, "l": 99, "c": 101, "v": 10} {
			series[key] = append(series[key].([]float64), value)
		}
	}
	return series
}

func setSignalStore(t *testing.T, s *Service, value M) {
	t.Helper()
	if err := s.app.Cache.SetShared(t.Context(), "ohlcv:v1:CME_MINI:MES1!:5m", value, time.Hour); err != nil {
		t.Fatal(err)
	}
}

func TestIntradayRollingWindowReusesClosedChunks(t *testing.T) {
	calls := 0
	s, _ := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			t.Fatal("scheduled store bypassed")
		}
		calls++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	for slot, user := range []string{"first", "second"} {
		count := 6 * (slot + 1)
		setSignalStore(t, s, signalStoreFixture(384-count, count, -1, time.Date(2026, 10, 12, 7, 1+30*slot, 0, 0, pacific())))
		if _, _, _, err := s.scan(core.WithUser(t.Context(), core.User{ID: user}), "MES1!", "CME_MINI", "2026-10-12"); err != nil {
			t.Fatal(err)
		}
		if calls != slot+1 {
			t.Fatalf("slot %d: %d model calls, want %d (only the new closed chunk)", slot, calls, slot+1)
		}
	}
}

func TestIntradayEarlyCloseChargesOnce(t *testing.T) {
	models, charges := 0, 0
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		models++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charges++ })
	setSignalStore(t, s, signalStoreFixture(306, 45, -1, time.Date(2026, 10, 12, 13, 5, 0, 0, pacific())))
	path := "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=CME_MINI&day=2026-10-12"
	for _, user := range []string{"first", "second"} {
		w := invoke(mux, "GET", path, nil, user)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"partial":true`) || charges != 1 || models != 8 {
			t.Fatal(w.Code, w.Body.String(), charges, models)
		}
	}
}

func TestIntradayHoleRereadsAfterOneHour(t *testing.T) {
	models, charges := 0, 0
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		models++
		return mockResponse(`{"choices":[{"message":{"content":"{\"signals\":[]}"}}]}`), nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { charges++ })
	setSignalStore(t, s, signalStoreFixture(306, 78, 30, time.Date(2026, 10, 12, 13, 5, 0, 0, pacific())))
	route := "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=CME_MINI&day=2026-10-12"
	invoke(mux, "GET", route, nil, "first")
	path := s.cacheFile("intraday-signals-v2", "2026-10-12-MES1_-CME_MINI")
	saved := readFile(path)
	reread, err := time.Parse(time.RFC3339, core.String(saved["rereadAfter"]))
	if err != nil || time.Until(reread) < 59*time.Minute || time.Until(reread) > time.Hour {
		t.Fatal(saved, err)
	}
	firstCalls := models
	invoke(mux, "GET", route, nil, "second")
	if charges != 1 || models != firstCalls {
		t.Fatal(charges, models)
	}
	saved["rereadAfter"] = time.Now().Add(-time.Minute).Format(time.RFC3339)
	if err := writeFile(path, saved); err != nil {
		t.Fatal(err)
	}
	setSignalStore(t, s, signalStoreFixture(306, 78, -1, time.Date(2026, 10, 12, 13, 5, 0, 0, pacific())))
	w := invoke(mux, "GET", route, nil, "second")
	if charges != 2 || strings.Contains(w.Body.String(), `"partial":true`) {
		t.Fatal(charges, w.Body.String())
	}
}

func TestIntradayMalformedSignalsAreNotCached(t *testing.T) {
	for _, reply := range []string{`null`, `{}`, `{"signals":null}`, `{"signals":[{"bar":999,"type":"buy"}]}`} {
		t.Run(reply, func(t *testing.T) {
			calls := 0
			var key string
			s, _ := newTestService(t, func(r *http.Request) (*http.Response, error) {
				calls++
				var body M
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				messages := core.Array(body["messages"])
				digest := sha256.Sum256([]byte(encode([]any{core.Object(messages[0])["content"], core.Object(messages[1])["content"]})))
				key = fmt.Sprintf("public:intraday-signal:v2:CME_MINI:MES1!:%s:%x", core.String(body["model"]), digest)
				return mockResponse(encode(M{"choices": []any{M{"message": M{"content": reply}}}})), nil
			})
			setSignalStore(t, s, signalStoreFixture(0, 6, -1, time.Date(2026, 10, 12, 13, 5, 0, 0, pacific())))
			ctx := core.WithUser(t.Context(), core.User{ID: "u"})
			if _, _, _, err := s.scan(ctx, "MES1!", "CME_MINI", "2026-10-12"); err == nil {
				t.Fatal("malformed signals accepted")
			}
			if hit, err := s.app.Cache.Get(ctx, "data:"+key, nil); hit || err != nil || calls != 1 {
				t.Fatal("malformed signals cached", hit, err, calls)
			}
		})
	}
}
