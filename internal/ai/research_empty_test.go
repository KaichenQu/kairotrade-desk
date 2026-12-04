package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

const reasoningOnlyResearch = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"private-reasoning-text\"}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"more\"},\"finish_reason\":\"length\"}]}\n\n" +
	"data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":4096,\"completion_tokens_details\":{\"reasoning_tokens\":4096}}}\n\n" +
	"data: [DONE]\n\n"

// modelUpstream answers each chat completion with the next response and records the request bodies.
type modelUpstream struct {
	mu     sync.Mutex
	bodies []M
}

func (u *modelUpstream) transport(next func(n int) *http.Response) mockTransport {
	return func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			return &http.Response{StatusCode: 404, Header: make(http.Header), Body: http.NoBody}, nil
		}
		var body M
		_ = json.NewDecoder(r.Body).Decode(&body)
		u.mu.Lock()
		u.bodies = append(u.bodies, body)
		n := len(u.bodies)
		u.mu.Unlock()
		return next(n), nil
	}
}

type settlements struct{ succeeded, failed, actual int }

func recordSettlements(app *core.App) *settlements {
	out := &settlements{}
	app.FinishMeteredCredits = func(_ context.Context, _, _, outcome string, actual int) (core.CreditSettlement, error) {
		switch outcome {
		case "succeeded":
			out.succeeded++
			out.actual = actual
		case "failed":
			out.failed++
		}
		return core.CreditSettlement{Settled: true}, nil
	}
	return out
}

func TestResearchRetriesReasoningOnlyAttemptOnce(t *testing.T) {
	upstream := &modelUpstream{}
	s, mux := newTestService(t, upstream.transport(func(n int) *http.Response {
		if n == 1 {
			return mockResponse(reasoningOnlyResearch)
		}
		return textStream("中文研究")
	}))
	settled := recordSettlements(s.app)
	var output bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究"}, "owner")
	body := w.Body.String()
	var retries []M
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var entry M
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err, line)
		}
		switch entry["msg"] {
		case "request_failed":
			t.Fatal(output.String())
		case "research_empty_retry":
			retries = append(retries, entry)
		}
	}
	if len(retries) != 1 {
		t.Fatal(output.String())
	}
	wantLog := M{"level": "WARN", "path": "site", "finish": "length", "output_tokens": 4096., "reasoning_tokens": 4096., "events": 3., "reasoning_deltas": 2.}
	for key, value := range wantLog {
		if retries[0][key] != value {
			t.Fatal(key, retries[0])
		}
	}
	if _, ok := retries[0]["request_id"]; !ok {
		t.Fatal(retries[0])
	}
	for _, forbidden := range []string{"private-reasoning-text", "中文研究", "fake", "api.deepseek.com"} {
		if strings.Contains(output.String(), forbidden) {
			t.Fatal(forbidden, output.String())
		}
	}
	if len(upstream.bodies) != 2 || upstream.bodies[0]["thinking"] != nil || core.Object(upstream.bodies[1]["thinking"])["type"] != "disabled" {
		t.Fatal(upstream.bodies)
	}
	if !strings.Contains(body, `"phase":"complete"`) || !strings.Contains(body, "中文研究") || strings.Contains(body, `"error"`) {
		t.Fatal(body)
	}
	want, err := llm.FlashChargeUnits(llm.Usage{Valid: true, PromptTokens: 100, CacheMissTokens: 100, CompletionTokens: 10, Created: 1792458000})
	if err != nil || settled.succeeded != 1 || int64(settled.actual) != want {
		t.Fatal(settled, want, err)
	}
}

func TestResearchSecondEmptyAttemptFailsWithSameMessage(t *testing.T) {
	upstream := &modelUpstream{}
	s, mux := newTestService(t, upstream.transport(func(int) *http.Response { return mockResponse(reasoningOnlyResearch) }))
	settled := recordSettlements(s.app)
	var output bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "lang": "zh"}, "owner")
	body := w.Body.String()
	if len(upstream.bodies) != 2 || !strings.Contains(body, `"code":"UPSTREAM_UNAVAILABLE"`) || !strings.Contains(body, "研究服务暂时不可用，请稍后重试。") {
		t.Fatal(len(upstream.bodies), body)
	}
	if settled.succeeded != 0 || settled.failed == 0 {
		t.Fatal(settled)
	}
	logs := failureLogs(t, &output)
	if len(logs) != 1 {
		t.Fatal(output.String())
	}
	want := M{"cause": "empty response", "path": "site", "finish": "length", "output_tokens": 4096., "reasoning_tokens": 4096., "events": 3., "reasoning_deltas": 2., "attempts": 2.}
	for key, value := range want {
		if logs[0][key] != value {
			t.Fatal(key, logs[0])
		}
	}
	for _, forbidden := range []string{"private-reasoning-text", "研究", "fake", "api.deepseek.com"} {
		if strings.Contains(output.String(), forbidden) {
			t.Fatal(forbidden, output.String())
		}
	}
}

func TestResearchDoesNotRetryNonEmptyFailures(t *testing.T) {
	upstream := &modelUpstream{}
	_, mux := newTestService(t, upstream.transport(func(int) *http.Response {
		return &http.Response{StatusCode: 401, Header: make(http.Header), Body: http.NoBody}
	}))
	if w := invoke(mux, "POST", "/api/research/run", M{"question": "研究"}, "owner"); len(upstream.bodies) != 1 || !strings.Contains(w.Body.String(), "MODEL_AUTH_FAILED") {
		t.Fatal(len(upstream.bodies), w.Body.String())
	}
	// DONE without usage is a missing-usage failure, not an empty answer, so research does not retry it.
	upstream = &modelUpstream{}
	_, mux = newTestService(t, upstream.transport(func(int) *http.Response { return mockResponse("data: [DONE]\n\n") }))
	if w := invoke(mux, "POST", "/api/research/run", M{"question": "研究"}, "owner"); len(upstream.bodies) != 1 || !strings.Contains(w.Body.String(), "UPSTREAM_UNAVAILABLE") {
		t.Fatal(len(upstream.bodies), w.Body.String())
	}
}

func TestExternalResearchEmptyLogsPersonalPath(t *testing.T) {
	upstream := &modelUpstream{}
	s, mux := newTestService(t, upstream.transport(func(int) *http.Response {
		return mockResponse("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"private-reasoning-text\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"more\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n")
	}))
	var output bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	w := invoke(mux, "POST", "/api/research/run", M{"question": "研究", "provider": "byok", "llm": M{"baseUrl": "https://openrouter.ai/api/v1", "apiKey": "fixture", "model": "m"}}, "owner")
	if len(upstream.bodies) != 1 || !strings.Contains(w.Body.String(), `"code":"UPSTREAM_UNAVAILABLE"`) {
		t.Fatal(len(upstream.bodies), w.Body.String())
	}
	logs := failureLogs(t, &output)
	if len(logs) != 1 || logs[0]["cause"] != "empty response" || logs[0]["path"] != "personal" || logs[0]["finish"] != "length" ||
		logs[0]["events"] != 2. || logs[0]["reasoning_deltas"] != 2. {
		t.Fatal(output.String())
	}
	for _, key := range []string{"output_tokens", "reasoning_tokens"} {
		if _, ok := logs[0][key]; ok {
			t.Fatal(key, logs[0])
		}
	}
	for _, forbidden := range []string{"openrouter.ai", "fixture", "private-reasoning-text"} {
		if strings.Contains(output.String(), forbidden) {
			t.Fatal(forbidden, output.String())
		}
	}
}
