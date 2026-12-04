package ai

import (
	"context"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentSignalGenerationReservesOnlyAtOwnership(t *testing.T) {
	var models, histories, reservations, settlements atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	s, mux := newTestService(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/history" {
			histories.Add(1)
			bars := []any{}
			for i := 0; i < 78; i++ {
				bars = append(bars, M{"time": time.Date(2020, 10, 12, 13, 30+i*5, 0, 0, time.UTC).Format(time.RFC3339), "open": 100, "high": 102, "low": 99, "close": 101, "volume": 10})
			}
			return mockResponse(encode(M{"bars": bars})), nil
		}
		if models.Add(1) == 1 {
			close(started)
			<-release
		}
		bar := int(models.Load())*6 - 1
		return mockResponse(encode(M{"choices": []any{M{"message": M{"content": encode(M{"signals": []any{M{"bar": bar, "type": "buy", "reason": "已验证"}}})}}}})), nil
	})
	setQuotaDecision(s.app, func(context.Context, string, bool) (core.CreditDecision, error) {
		reservations.Add(1)
		return core.CreditDecision{Allowed: true, WithinFree: true}, nil
	})
	observeSettlement(s.app, func(context.Context, string, bool, bool) { settlements.Add(1) })
	path := "/api/intraday-signals?symbol=TEST1!&exchange=CME_MINI&day=2020-10-12"
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- invoke(mux, "GET", path, nil, "first") }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("model never started")
	}
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { second <- invoke(mux, "GET", path, nil, "second") }()
	close(release)
	for _, result := range []chan *httptest.ResponseRecorder{first, second} {
		select {
		case out := <-result:
			if out.Code != 200 || !strings.Contains(out.Body.String(), "已验证") {
				t.Fatal(out.Code, out.Body.String())
			}
		case <-time.After(time.Second):
			t.Fatal("signal request did not finish")
		}
	}
	if models.Load() != 13 || histories.Load() != 1 || reservations.Load() != 1 || settlements.Load() != 1 {
		t.Fatalf("model/history/reserve/settle=%d/%d/%d/%d", models.Load(), histories.Load(), reservations.Load(), settlements.Load())
	}
}
