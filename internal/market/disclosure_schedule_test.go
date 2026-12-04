package market

import (
	"context"
	"encoding/json"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestDisclosureReadersNeverCollect(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return htmlResponse(congressPage(1), 200), nil
	})
	for _, path := range []string{"/api/disclosures", "/api/disclosures?symbol=NVDA", "/api/disclosures?refresh=1"} {
		status, body := request(t, mux, path)
		if calls.Load() != 0 || (path == "/api/disclosures?refresh=1" && status != 403) {
			t.Fatal(status, body, calls.Load())
		}
	}
	for _, user := range []core.User{{}, {ID: "member", Email: "member@example.invalid"}, {ID: "owner", Email: "user@example.com"}} {
		r := httptest.NewRequest(http.MethodPost, "/api/disclosures/refresh?dataset=congress", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), user)))
		if w.Code != 404 || calls.Load() != 0 {
			t.Fatal("manual refresh remained available", user.ID, w.Code, calls.Load())
		}
	}
	s.app.Cache.Set(context.Background(), dataKey("congress"), M{"rows": []any{}, "at": time.Now().UnixMilli(), "fetchedAt": "saved"}, retention)
	for _, symbol := range []string{"", "NVDA", "AAPL"} {
		status, body := request(t, mux, "/api/disclosures?symbol="+symbol)
		if status != 200 || body["cached"] != true || calls.Load() != 0 {
			t.Fatal(body, calls.Load())
		}
	}
}

func TestDisclosureScheduleTwiceDailyAcrossInstancesAndRestarts(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		page := congressPage(1)
		if r.URL.Path == "/insiders/" {
			page = `<script>const recentInsiderTransactionsData = [];</script>`
		} else if r.URL.Path == "/darkpool/" {
			page = `<h2>Yesterday</h2><table id="myTable"><thead><tr><th>Stock</th><th>Short</th><th>Total</th><th>DPI</th></tr></thead><tbody><tr><td>NVDA</td><td>40</td><td>100</td><td>0.4</td></tr></tbody></table>`
		}
		return htmlResponse(page, 200), nil
	})
	s := officialFixture(t, redis, transport)
	other := officialFixture(t, redis, transport)
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	s.now, other.now = func() time.Time { return now }, func() time.Time { return now }
	ctx := context.Background()
	mux := http.NewServeMux()
	s.Register(mux)
	for window := 0; window < 3; window++ {
		for minute := 0; minute < 3; minute++ {
			s.refreshScheduledDisclosures(ctx)
			other.refreshScheduledDisclosures(ctx)
			now = now.Add(time.Minute)
			redis.FastForward(time.Minute)
		}
		if calls.Load() != int32((window+1)*3) {
			t.Fatal("unexpected scheduled calls", window, calls.Load())
		}
		for _, dataset := range []string{"congress", "insiders", "offexchange"} {
			_, result := request(t, mux, "/api/disclosures?dataset="+dataset)
			if result["status"] != "ready" || result["cached"] != true {
				raw, _ := json.Marshal(result)
				t.Fatal(string(raw))
			}
		}
		now = now.Truncate(12 * time.Hour).Add(11*time.Hour + 59*time.Minute)
		other.refreshScheduledDisclosures(ctx)
		if calls.Load() != int32((window+1)*3) {
			t.Fatal("restart repeated current window")
		}
		now = now.Add(time.Minute)
		redis.FastForward(12 * time.Hour)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	s.RunDisclosureRefresh(cancelCtx)
	if calls.Load() != 9 {
		t.Fatal("canceled worker fetched")
	}
}

func TestDisclosureScheduleFailureKeepsSnapshotUntilNextWindow(t *testing.T) {
	var calls atomic.Int32
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return htmlResponse("private upstream failure", 500), nil
	})
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := context.Background()
	s.app.Cache.Set(ctx, dataKey("congress"), M{"rows": []any{}, "at": now.Add(-24 * time.Hour).UnixMilli(), "fetchedAt": "original"}, retention)
	for _, dataset := range []string{"insiders", "offexchange"} {
		s.app.Cache.Set(ctx, dataKey(dataset), M{"rows": []any{}, "at": now.UnixMilli()}, retention)
	}
	s.refreshScheduledDisclosures(ctx)
	now = now.Add(time.Hour)
	s.refreshScheduledDisclosures(ctx)
	if calls.Load() != 1 {
		t.Fatal("failed window repeated", calls.Load())
	}
	value := s.getDisclosure(ctx, disclosureInput{"congress", "", false, "zh"})
	if value["fetchedAt"] != "original" || value["status"] != "stale" {
		t.Fatal(value)
	}
	now = now.Add(11 * time.Hour)
	redis.FastForward(12 * time.Hour)
	s.refreshScheduledDisclosures(ctx)
	if calls.Load() != 2 {
		t.Fatal("next window did not attempt refresh", calls.Load())
	}
}
