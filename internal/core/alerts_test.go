package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func readyApp() *App {
	app := &App{Env: map[string]string{"SUPABASE_URL": "https://fixture.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "fixture-key", "DEEPSEEK_API_KEY": "fixture-model", "TV_SERVICE_URL": "http://feed.test"}, KnowledgeReady: func() bool { return true }, Cache: NewCache("")}
	app.Client = &http.Client{Transport: healthTransport(func(r *http.Request) (*http.Response, error) {
		body := "17"
		if r.URL.Path == "/health" {
			body = `{"status":"ok"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	return app
}

func TestReadinessListsActiveAlertsAsDegraded(t *testing.T) {
	app := readyApp()
	probe := func() (int, map[string]any) { return probeReadiness(app, httptest.NewRequest("GET", "/readyz", nil)) }
	if code, body := probe(); code != 200 || body["status"] != "ready" || body["alerts"] != nil {
		t.Fatal(code, body)
	}
	for _, name := range []string{"feed", "feedRestarts", "redisMemory"} {
		app.SetAlert(name, true)
		code, body := probe()
		if code != 200 || body["status"] != "degraded" || !slices.Equal(body["alerts"].([]string), []string{name}) || body["dependencies"].(map[string]string)["tradingview"] != "ok" {
			t.Fatal(name, code, body)
		}
		app.SetAlert(name, false)
		if code, body := probe(); code != 200 || body["status"] != "ready" || body["alerts"] != nil {
			t.Fatal(name, "cleared", code, body)
		}
	}
	for _, name := range []string{"redisMemory", "feed", "feedRestarts"} {
		app.SetAlert(name, true)
	}
	if _, body := probe(); !slices.Equal(body["alerts"].([]string), []string{"feed", "feedRestarts", "redisMemory"}) {
		t.Fatal(body)
	}
	// An alert never turns an unavailable API ready, nor a ready one unavailable.
	delete(app.Env, "DEEPSEEK_API_KEY")
	if code, body := probe(); code != 503 || body["status"] != "unavailable" {
		t.Fatal(code, body)
	}
}

func TestRedisMemoryHighAtEightyPercentOfACap(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		used, limit uint64
		high        bool
	}{{80 * mb, 100 * mb, true}, {95 * mb, 100 * mb, true}, {79 * mb, 100 * mb, false}, {900 * mb, 0, false}} {
		if redisMemoryHigh(c.used, c.limit) != c.high {
			t.Fatal(c)
		}
	}
}
