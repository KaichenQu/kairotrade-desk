package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestClassifyMapsEveryFailureToOneKind(t *testing.T) {
	var syntax error = json.Unmarshal([]byte("{"), &map[string]any{})
	for _, tc := range []struct {
		name string
		err  error
		want Failure
	}{
		{"success", nil, FailureNone},
		{"local validation", &RequestError{"INVALID_MESSAGES", core.Copy("x", "x")}, FailureInvalid},
		{"local configuration", localError("invalid xAI output limit"), FailureInvalid},
		{"untrusted endpoint", errUntrustedEndpoint, FailureInvalid},
		{"caller cancelled", context.Canceled, FailureCancelled},
		{"cancelled inside transport", &url.Error{Op: "Post", URL: "https://api.deepseek.com", Err: context.Canceled}, FailureCancelled},
		{"call budget", fmt.Errorf("read: %w", context.DeadlineExceeded), FailureTimeout},
		{"stream idle", core.ErrIdleTimeout, FailureTimeout},
		{"rate limited", &UpstreamError{429}, FailureRateLimited},
		{"bad credentials", &UpstreamError{401}, FailureRejected},
		{"provider balance", &UpstreamError{402}, FailureRejected},
		{"unknown model", &UpstreamError{404}, FailureRejected},
		{"provider 500", &UpstreamError{500}, FailureUnavailable},
		{"provider 503", &UpstreamError{503}, FailureUnavailable},
		{"open circuit", &url.Error{Op: "Post", URL: "https://api.deepseek.com", Err: &core.CircuitOpenError{Host: "api.deepseek.com"}}, FailureUnavailable},
		{"saturated gate", &url.Error{Op: "Post", URL: "https://api.deepseek.com", Err: core.ErrUpstreamSaturated}, FailureUnavailable},
		{"connection reset", errors.New("network connection reset"), FailureUnavailable},
		{"stream error event", errStreamFailed, FailureUnavailable},
		{"stream cut short", io.ErrUnexpectedEOF, FailureUnavailable},
		{"invalid JSON body", syntax, FailureMalformed},
		{"wrong JSON shape", json.Unmarshal([]byte(`[]`), &map[string]any{}), FailureMalformed},
		{"missing usage", errMissingUsage, FailureMalformed},
		{"invalid usage", errInvalidUsage, FailureMalformed},
	} {
		if got := Classify(tc.err); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.name, got, tc.want)
		}
	}
}

func TestOnlyBrokenConnectionsAreReplayed(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{errors.New("network connection reset"), true},
		{io.ErrUnexpectedEOF, true},
		{io.EOF, true},
		{errors.New("broken pipe"), true},
		{nil, false},
		{&UpstreamError{503}, false},
		{&core.CircuitOpenError{Host: "api.deepseek.com"}, false},
		{core.ErrUpstreamSaturated, false},
		{context.DeadlineExceeded, false},
		{context.Canceled, false},
		{core.ErrIdleTimeout, false},
		{errMissingUsage, false},
	} {
		if Retryable(tc.err) != tc.want {
			t.Errorf("%v: want %v", tc.err, tc.want)
		}
	}
}

// Both protocols must report the same kind for the same provider behaviour, so a caller's
// quota release and error message do not depend on which one it used.
func TestStreamAndCompletionShareFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		hang   bool
		want   Failure
	}{
		{"rate limited", 429, "", false, FailureRateLimited},
		{"rejected", 401, "", false, FailureRejected},
		{"provider down", 503, "", false, FailureUnavailable},
		{"no answer in time", 200, "", true, FailureTimeout},
	} {
		for _, stream := range []bool{false, true} {
			stop := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.hang {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
					case <-stop:
					}
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			c := New(&core.App{Env: map[string]string{"NODE_ENV": "development"}, Client: server.Client()})
			c.idleTimeout = 50 * time.Millisecond
			override := map[string]any{"baseUrl": server.URL, "apiKey": "fixture", "model": "fixture"}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			var err error
			if stream {
				err = c.Stream(context.Background(), httptest.NewRecorder(), "", nil, override, nil)
			} else {
				_, _, err = c.Complete(ctx, "", nil, override, 0, false)
			}
			cancel()
			close(stop)
			server.Close()
			if got := Classify(err); got != tc.want {
				t.Errorf("%s stream=%v: got %s (%v)", tc.name, stream, got, err)
			}
		}
	}
}

func TestMalformedAnswersClassifyAlikeAcrossProtocols(t *testing.T) {
	for _, stream := range []bool{false, true} {
		c := fakeClient(func(*http.Request) (*http.Response, error) {
			if stream {
				return response("data: {\"choices\":[]}\n\ndata: [DONE]\n\n"), nil
			}
			return response("{not json"), nil
		})
		var err error
		if stream {
			prepared, _ := c.PrepareMessages(nil, nil)
			_, err = c.StreamPreparedMetered(context.Background(), httptest.NewRecorder(), "", prepared, 16, nil)
		} else {
			_, _, err = c.Complete(context.Background(), "", nil, nil, 0, false)
		}
		if Classify(err) != FailureMalformed {
			t.Fatal(stream, err)
		}
	}
}

func TestModelHostCircuitOpensOnServerErrorsOnly(t *testing.T) {
	for _, tc := range []struct {
		status int
		open   bool
	}{{503, true}, {500, true}, {429, false}, {401, false}} {
		calls := 0
		c := fakeClient(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		for i := 0; i < core.DefaultUpstreamPolicy.FailureThreshold; i++ {
			_, _, _ = c.Complete(context.Background(), "", nil, nil, 0, false)
		}
		_, _, err := c.Complete(context.Background(), "", nil, nil, 0, false)
		if errors.Is(err, core.ErrCircuitOpen) != tc.open || (tc.open && calls != core.DefaultUpstreamPolicy.FailureThreshold) {
			t.Fatal(tc.status, err, calls)
		}
		if tc.open && Classify(err) != FailureUnavailable {
			t.Fatal("open circuit must read as unavailable", err)
		}
	}
}

func TestConnectionTestRejectsUntrustedEndpointWithoutVendorNames(t *testing.T) {
	calls := 0
	c := New(&core.App{Env: map[string]string{"NODE_ENV": "production"}, Client: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		calls++
		return response(`{}`), nil
	})}})
	result := c.Test(context.Background(), map[string]any{"baseUrl": "https://custom.example/v1", "apiKey": "fixture-key", "model": "custom-model"})
	want := "Shared mode requires an official HTTPS model address. Choose a supported official provider preset; local and custom hosts require development mode."
	if result["ok"] != false || result["error"] != want || calls != 0 {
		t.Fatal("connection test must return neutral guidance before upstream I/O", result, calls)
	}
	zh := c.Test(core.WithLanguage(context.Background(), core.Chinese), map[string]any{"baseUrl": "https://custom.example/v1", "apiKey": "fixture-key", "model": "custom-model"})
	if zh["ok"] != false || zh["error"] != "请选择支持的 HTTPS 模型地址。本机或自定义地址仅在开发模式下可用。" || calls != 0 {
		t.Fatal("Chinese connection guidance", zh, calls)
	}
}

func TestProvidersKeepTheirOwnRequestRules(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client func(*core.App) *Client
		model  string
		effort any
	}{
		{"DeepSeek maps retired Flash names", New, "deepseek-flash", nil},
		{"xAI adds reasoning effort", NewXAI, "grok-4.7", "medium"},
	} {
		var body map[string]any
		app := &core.App{Env: map[string]string{"DEEPSEEK_API_KEY": "k", "XAI_API_KEY": "k", "DEEPSEEK_SIGNAL_MODEL": "deepseek-v4-flash", "XAI_REASONING_EFFORT": "medium"},
			Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				return response("data: [DONE]\n\n"), nil
			})}}
		c := tc.client(app)
		if err := c.Stream(context.Background(), httptest.NewRecorder(), "", nil, nil, nil); err != nil || body["model"] != tc.model || body["reasoning_effort"] != tc.effort {
			t.Fatal(tc.name, err, body)
		}
	}
	app := &core.App{Env: map[string]string{"XAI_API_KEY": "k", "XAI_REASONING_EFFORT": "max"}, Client: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid effort reached the provider")
		return nil, nil
	})}}
	if err := NewXAI(app).Stream(context.Background(), httptest.NewRecorder(), "", nil, nil, nil); Classify(err) != FailureInvalid {
		t.Fatal(err)
	}
}
