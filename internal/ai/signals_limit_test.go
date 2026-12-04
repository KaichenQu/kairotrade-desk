package ai

import (
	"context"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManualSignalsLimitRejectsNewFilesButAllowsExistingUpdates(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("manual signals called upstream")
		return nil, nil
	})
	for i := 0; i < manualSignalFileLimit; i++ {
		if err := writeFile(s.manualSignalPath("alice", fmt.Sprint(i)), M{"signals": []any{}}); err != nil {
			t.Fatal(err)
		}
	}
	body := M{"symbol": "AAPL", "exchange": "NASDAQ", "month": "2026-10", "time": "2026-10-20T00:00:00Z", "type": "buy"}
	w := invoke(mux, "POST", "/api/ai-signals/record", body, "alice")
	if w.Code != 429 {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := os.Rename(s.manualSignalPath("alice", "0"), s.manualSignalPath("alice", "2026-10-AAPL-NASDAQ")); err != nil {
		t.Fatal(err)
	}
	w = invoke(mux, "POST", "/api/ai-signals/record", body, "alice")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Replaying an existing signal remains idempotent even at the file cap.
	w = invoke(mux, "POST", "/api/ai-signals/record", body, "alice")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestManualSignalTotalBytesLimit(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected upstream"); return nil, nil })
	dir := filepath.Dir(s.manualSignalPath("alice", "fixture"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "other.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(64 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	w := invoke(mux, "POST", "/api/ai-signals/record", M{"symbol": "AAPL", "exchange": "NASDAQ", "month": "2026-10", "time": "2026-10-20T00:00:00Z", "type": "buy"}, "alice")
	if w.Code != 429 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestManualSignalSingleFileLimit(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected upstream"); return nil, nil })
	signals := []any{}
	for i := 0; i < 1000; i++ {
		signals = append(signals, M{"time": fmt.Sprint(i), "type": "buy", "reason": "a sufficiently long fixture reason to exceed the bounded file size"})
	}
	if err := writeFile(s.manualSignalPath("alice", "2026-10-AAPL-NASDAQ"), M{"signals": signals}); err != nil {
		t.Fatal(err)
	}
	w := invoke(mux, "POST", "/api/ai-signals/record", M{"symbol": "AAPL", "exchange": "NASDAQ", "month": "2026-10", "time": "2026-10-20T00:00:00Z", "type": "buy"}, "alice")
	if w.Code != 429 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestIntradayEmptySessionReleasesReservation(t *testing.T) {
	for _, mode := range []string{"no-bars", "other-day", "before-open"} {
		t.Run(mode, func(t *testing.T) {
			s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/history" {
					t.Fatal("empty session called model", r.URL)
				}
				bars := []any{}
				if mode != "no-bars" {
					stamp := "2020-10-12T13:25:00Z"
					if mode == "other-day" {
						stamp = "2020-10-09T13:30:00Z"
					}
					bars = append(bars, M{"time": stamp, "open": 100, "high": 102, "low": 99, "close": 101})
				}
				return mockResponse(encode(M{"bars": bars})), nil
			})
			reserves, releases, completed := 0, 0, 0
			reserve := s.app.ReserveCredits
			s.app.ReserveCredits = func(ctx context.Context, uid, kind string, maximum int) (core.CreditReservation, error) {
				reserves++
				return reserve(ctx, uid, kind, maximum)
			}
			s.app.FinishCredits = func(_ context.Context, _, _, outcome string, _ int) (core.CreditSettlement, error) {
				if outcome == "succeeded" {
					completed++
				} else if outcome == "failed" {
					releases++
				}
				return core.CreditSettlement{Settled: true}, nil
			}
			for range 2 {
				w := invoke(mux, "GET", "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=CME_MINI&day=2020-10-12", nil, "alice")
				if w.Code != 200 || !strings.Contains(w.Body.String(), `"signals":[]`) {
					t.Fatal(w.Code, w.Body.String())
				}
			}
			if reserves != 2 || releases != 2 || completed != 0 {
				t.Fatal("reserve/release/complete", reserves, releases, completed)
			}
			if hit := readFile(s.cacheFile("intraday-signals-v2", "2020-10-12-MES1_-CME_MINI")); hit != nil {
				t.Fatal("empty session was cached", hit)
			}
		})
	}
}

func TestIntradayFutureDayRejectedBeforeReservation(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("future day contacted upstream")
		return nil, nil
	})
	s.app.ReserveCredits = func(context.Context, string, string, int) (core.CreditReservation, error) {
		t.Fatal("future day reserved credits")
		return core.CreditReservation{}, nil
	}
	day := time.Now().In(pacific()).AddDate(0, 0, 1).Format("2006-01-02")
	if validateSignal("MES1!", "CME_MINI", day, true) {
		t.Fatal("future day accepted")
	}
	w := invoke(mux, "GET", "/api/intraday-signals?lang=zh&symbol=MES1!&exchange=CME_MINI&day="+day, nil, "alice")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "日内信号只支持今天或过去的交易日。") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = invoke(mux, "GET", "/api/intraday-signals?lang=en&symbol=MES1!&exchange=CME_MINI&day=2099-13-45", nil, "alice")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Choose a ticker, exchange, and trading day.") {
		t.Fatal(w.Code, w.Body.String())
	}
}
