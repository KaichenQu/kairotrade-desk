package ai

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func TestFailedResearchEmitsOneCorrelatedRedactedFailureLog(t *testing.T) {
	s, mux := newTestService(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 401, Header: make(http.Header), Body: http.NoBody}, nil
	})
	s.app.Env["NODE_ENV"], s.app.Env["ALLOW_LOCAL_PREVIEW"] = "development", "true"
	var output bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	h := core.Handler(s.app, mux)
	r := httptest.NewRequest("POST", "/api/research/run", strings.NewReader(`{"question":"general market research"}`))
	r.Host = "127.0.0.1:3000"
	r.RemoteAddr = "127.0.0.1:4555"
	r.Header.Set("Origin", "http://127.0.0.1:5174")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			t.Fatal(line)
		}
		if event["msg"] == "request_failed" {
			count++
			if event["code"] != "MODEL_AUTH_FAILED" || event["request_id"] != w.Header().Get("X-Request-Id") {
				t.Fatal(event)
			}
		}
	}
	if count != 1 || !strings.Contains(w.Body.String(), `"requestId":"`+w.Header().Get("X-Request-Id")+`"`) {
		t.Fatal(count, output.String(), w.Body.String())
	}
}
