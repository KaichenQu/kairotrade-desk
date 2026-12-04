package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func fakeClient(fn transport) *Client {
	return New(&core.App{Env: map[string]string{"DEEPSEEK_API_KEY": "fixture-key"}, Client: &http.Client{Transport: fn}})
}
func TestOverrideAndImages(t *testing.T) {
	for _, raw := range []any{nil, map[string]any{"baseUrl": "http://localhost", "apiKey": "k"}, map[string]any{"baseUrl": "file:///x", "apiKey": "k", "model": "m"}, map[string]any{"baseUrl": "https://", "apiKey": "k", "model": "m"}} {
		if SanitizeOverride(raw) != nil {
			t.Fatal("invalid override accepted")
		}
	}
	override := SanitizeOverride(map[string]any{"baseUrl": " https://example.test/v1/// ", "apiKey": " k ", "model": " m "})
	if override["baseUrl"] != "https://example.test/v1" || override["model"] != "m" {
		t.Fatal(override)
	}
	if !HasImage([]any{map[string]any{"content": []any{map[string]any{"type": "image"}}}}) || HasImage([]any{map[string]any{"content": "image"}}) {
		t.Fatal("vision dispatch")
	}
}
func TestFlashReasoningAndTextSSE(t *testing.T) {
	var body map[string]any
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		return response("data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"推理\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"中文答案\"}}]}\n\ndata: [DONE]\n\n"), nil
	})
	c.app.Env["DEEPSEEK_MODEL"] = "pro"
	c.app.Env["DEEPSEEK_SIGNAL_MODEL"] = "deepseek-v4-flash"
	w := httptest.NewRecorder()
	text := ""
	if e := c.Stream(context.Background(), w, "system", []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "a"}, map[string]any{"type": "text", "text": "b"}}}}, nil, func(s string) { text += s }); e != nil {
		t.Fatal(e)
	}
	if body["model"] != "deepseek-flash" || text != "中文答案" || !strings.Contains(w.Body.String(), "thinking") {
		t.Fatal(body, w.Body.String())
	}
	messages := core.Array(body["messages"])
	if core.Object(messages[1])["content"] != "a\n\nb" {
		t.Fatal(messages)
	}
}

func TestCompleteJSONUsageAndCustomTest(t *testing.T) {
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		return response(`{"model":"custom","choices":[{"message":{"content":"{\"signals\":[]}"}}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`), nil
	})
	value, usage, e := c.CompleteJSON(context.Background(), "s", []any{})
	if e != nil || usage.PromptTokens != 12 || usage.CompletionTokens != 4 || value["signals"] == nil {
		t.Fatal(value, usage, e)
	}
	c.app.Env["NODE_ENV"] = "development"
	result := c.Test(context.Background(), SanitizeOverride(map[string]any{"baseUrl": "http://mock.test", "apiKey": "custom-key", "model": "custom"}))
	if result["ok"] != true || result["model"] != "custom" {
		t.Fatal(result)
	}
}
func TestRetriesBeforeFirstFrameOnly(t *testing.T) {
	var calls int
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("network connection reset")
		}
		return response("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"), nil
	})
	if e := c.Stream(context.Background(), httptest.NewRecorder(), "", nil, nil, nil); e != nil || calls != 2 {
		t.Fatal(e, calls)
	}
	calls = 0
	c.app.Client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(io.MultiReader(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n"), brokenReader{}))}, nil
	})
	if e := c.Stream(context.Background(), httptest.NewRecorder(), "", nil, nil, nil); e == nil || calls != 1 {
		t.Fatal("retried emitted response", e, calls)
	}
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func TestCancellationReachesRealUpstream(t *testing.T) {
	cancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"start\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	}))
	defer server.Close()
	c := fakeClient(nil)
	c.app.Env["NODE_ENV"] = "development"
	c.app.Client = server.Client()
	override := map[string]any{"baseUrl": server.URL, "apiKey": "fake", "model": "fake"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := c.Stream(ctx, httptest.NewRecorder(), "", nil, override, func(string) { cancel() })
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("upstream request leaked")
	}
}
func TestErrorRedactsCredentialAndNoRetryOnHTTP(t *testing.T) {
	var calls atomic.Int32
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 401, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("wrong fixture-key credential"))}, nil
	})
	e := c.Stream(context.Background(), httptest.NewRecorder(), "", nil, nil, nil)
	var upstream *UpstreamError
	if !errors.As(e, &upstream) || upstream.StatusCode != 401 || strings.Contains(e.Error(), "fixture-key") || strings.Contains(e.Error(), "wrong") || calls.Load() != 1 {
		t.Fatal(e, calls.Load())
	}
}

func TestHTTPRejectionCarriesOnlyStatus(t *testing.T) {
	for _, status := range []int{401, 402, 404, 429, 500, 503} {
		c := fakeClient(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader("private-provider-detail fixture-key"))}, nil
		})
		_, err := c.request(context.Background(), "https://api.deepseek.com/chat/completions", "fixture-key", map[string]any{})
		var upstream *UpstreamError
		if !errors.As(err, &upstream) || upstream.StatusCode != status ||
			strings.Contains(err.Error(), "private-provider-detail") || strings.Contains(err.Error(), "fixture-key") {
			t.Fatal(status, err)
		}
	}
}
func TestUTF8SplitFrames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, b := range []byte("data: {\"choices\":[{\"delta\":{\"content\":\"逐字中文\"}}]}\n\n") {
			_, _ = w.Write([]byte{b})
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()
	c := New(&core.App{Env: map[string]string{"NODE_ENV": "development"}, Client: server.Client()})
	w := httptest.NewRecorder()
	e := c.Stream(context.Background(), w, "", nil, map[string]any{"baseUrl": server.URL, "apiKey": "fake", "model": "m"}, nil)
	if e != nil || !strings.Contains(w.Body.String(), "逐字中文") {
		t.Fatal(e, w.Body.String())
	}
}

func TestStalledStreamEndsWithIdleTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	c := New(&core.App{Env: map[string]string{"NODE_ENV": "development"}, Client: server.Client()})
	c.idleTimeout = 30 * time.Millisecond
	start := time.Now()
	err := c.Stream(context.Background(), httptest.NewRecorder(), "", nil, map[string]any{"baseUrl": server.URL, "apiKey": "fixture", "model": "fixture"}, nil)
	if !errors.Is(err, core.ErrIdleTimeout) || time.Since(start) > time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestReasoningStreamIdleBudget(t *testing.T) {
	if New(&core.App{}).idleTimeout != 120*time.Second {
		t.Fatal("reasoning streams need a two-minute idle budget")
	}
}

func TestUnconfiguredModelDoesNotExposeOperatorInstructions(t *testing.T) {
	_, err := New(&core.App{Env: map[string]string{}}).PrepareMessages([]any{}, nil)
	var request *RequestError
	if !errors.As(err, &request) || request.Code != "MODEL_UNCONFIGURED" || strings.Contains(request.Error(), "服务端") || strings.Contains(request.Error(), "DeepSeek") {
		t.Fatal(err)
	}
}

func TestWithoutThinkingOnlyChangesTheOptedInClient(t *testing.T) {
	var body map[string]any
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		return response(`{"choices":[{"message":{"content":"{}"}}]}`), nil
	})
	if _, _, e := c.CompleteJSON(context.Background(), "s", []any{}); e != nil || body["thinking"] != nil {
		t.Fatal(body, e)
	}
	if _, _, e := c.WithoutThinking().CompleteJSON(context.Background(), "s", []any{}); e != nil || core.Object(body["thinking"])["type"] != "disabled" {
		t.Fatal(body, e)
	}
}
