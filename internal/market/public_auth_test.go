package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestPublicConfigurationBootstrapsAuthenticationWithoutUpstreamCalls(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("public configuration contacted an upstream")
		return nil, nil
	})
	s.app.Env = map[string]string{"OWNER_EMAIL": "owner@example.com", "SUPABASE_URL": "https://project.supabase.co", "SUPABASE_PUBLISHABLE_KEY": "sb_publishable_unit-public", "SUPABASE_SERVICE_ROLE_KEY": "private-service-role", "SUPABASE_JWT_SECRET": "private-jwt"}
	w := httptest.NewRecorder()
	s.config(w, httptest.NewRequest("GET", "/api/config", nil))
	var body M
	if err := core.Decode(httptest.NewRequest("POST", "/", strings.NewReader(w.Body.String())), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || body["ownerEmail"] != nil || strings.Contains(w.Body.String(), "ownerEmail") || strings.Contains(w.Body.String(), "owner@example.com") || obj(body["auth"])["configured"] != true || strings.Contains(w.Body.String(), "private-") {
		t.Fatal("public configuration leaked or changed its contract", w.Code, w.Body.String())
	}
}

func TestFeedFailureNeverReturnsInternalAddresses(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connect to 192.0.2.3 or 127.0.0.1 failed")
	})
	s.app.Env["TV_SERVICE_URL"] = "http://192.0.2.3:8000"
	for _, path := range []string{"/api/token", "/api/live?symbol=AAPL&exchange=NASDAQ&interval=5m"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 502 || strings.Contains(w.Body.String(), "10.0.") || strings.Contains(w.Body.String(), "127.0.0.1") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestLiveUsesRequestLanguagePrecedence(t *testing.T) {
	_, mux := testService(t, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("feed offline")
	})
	for _, tc := range []struct{ query, header, want string }{
		{"&lang=en-US", "zh-CN", "The market feed is temporarily unavailable."},
		{"", "zh-CN", "行情服务暂不可用。"},
		{"", "", "The market feed is temporarily unavailable."},
	} {
		r := httptest.NewRequest("GET", "/api/live?symbol=AAPL&exchange=NASDAQ&interval=5m"+tc.query, nil)
		r.Header.Set("Accept-Language", tc.header)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}

func TestMarketBarsAndLiveWithoutExternalFeed(t *testing.T) {
	var feedCalls, dailyCalls int
	now := time.Date(2026, 10, 23, 16, 0, 0, 0, time.UTC)
	s, _, _ := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "127.0.0.1" {
			feedCalls++
			return nil, syscall.ECONNREFUSED
		}
		if strings.Contains(r.URL.Path, "/v8/finance/chart/AAPL") && r.URL.Query().Get("interval") == "1d" {
			dailyCalls++
			return jsonResponse(dailyChart(now.Unix())), nil
		}
		t.Fatalf("unexpected request: %s", r.URL)
		return nil, nil
	})
	ctx := context.Background()
	daily := barInput{symbol: "AAPL", exchange: "NASDAQ", interval: "1d", count: 1}
	value, err := s.loadBars(ctx, daily)
	if err != nil || len(arr(value["bars"])) != 1 || dailyCalls != 1 || feedCalls != 1 {
		t.Fatalf("daily fallback: %v %v, daily=%d feed=%d", value, err, dailyCalls, feedCalls)
	}
	if err := s.saveDaily(ctx, "AAPL", value); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	status, body := request(t, mux, "/api/bars?symbol=AAPL&exchange=NASDAQ&interval=1d&nBars=1")
	if status != 200 || len(arr(body["bars"])) != 1 {
		t.Fatalf("stored daily bars: %d %v", status, body)
	}

	intraday := barInput{symbol: daily.symbol, exchange: daily.exchange, interval: "5m", count: 1}
	if value, err := s.loadBars(ctx, intraday); !errors.Is(err, errFeedUnavailable) || value != nil || dailyCalls != 1 {
		t.Fatalf("intraday unexpectedly had data: %v %v, daily=%d", value, err, dailyCalls)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/bars?symbol=AAPL&exchange=NASDAQ&interval=5m&nBars=1", nil)
	mux.ServeHTTP(w, r.WithContext(core.WithUser(ctx, core.User{ID: "fixture"})))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SNAPSHOT_PENDING") {
		t.Fatalf("intraday state: %d %s", w.Code, w.Body.String())
	}
	status, body = request(t, mux, "/api/live?symbol=AAPL&exchange=NASDAQ&interval=5m")
	if status != 502 || body["code"] != "FEED_UNAVAILABLE" {
		t.Fatalf("live state: %d %v", status, body)
	}
}
