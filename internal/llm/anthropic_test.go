package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func nativeTestClient(t *testing.T, handler http.HandlerFunc) *Anthropic {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := NewAnthropic(&core.App{Env: map[string]string{"ANTHROPIC_API_KEY": "fixture-key"}, Client: server.Client()})
	c.endpoint = server.URL + "/v1/messages"
	return c
}

var nativeMessages = []any{map[string]any{"role": "user", "content": "hello"}}

func TestAnthropicJSONNativeContractAndUsage(t *testing.T) {
	c := nativeTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || r.Header.Get("x-api-key") != "fixture-key" || r.Header.Get("anthropic-version") != "2026-10-21" || r.URL.Path != "/v1/messages" {
			t.Error("invalid native request")
		}
		format := core.Object(core.Object(body["output_config"])["format"])
		if core.Object(body["thinking"])["type"] != "disabled" {
			t.Error("paid JSON request must disable thinking")
		}
		if body["temperature"] != nil || body["response_format"] != nil || body["stream"] != nil || body["model"] != anthropicDefaultModel || body["max_tokens"] != float64(512) || format["type"] != "json_schema" || core.Object(format["schema"])["additionalProperties"] != false {
			t.Error(body)
		}
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"{\"ticker\":\"NVDA\"}"}],"stop_reason":"end_turn","usage":{"input_tokens":25,"output_tokens":15,"cache_read_input_tokens":300,"cache_creation_input_tokens":200}}`)
	})
	var logs bytes.Buffer
	c.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	result, u, err := c.CompleteJSONBounded(context.Background(), "system", nativeMessages, 32<<10, 512, scanCommentSchema)
	if err != nil || result["ticker"] != "NVDA" || !u.Valid || u.InputTokens != 25 || u.OutputTokens != 15 || u.CacheReadTokens != 300 || u.CacheWriteTokens != 200 {
		t.Fatal(result, u, err)
	}
	var logged map[string]any
	if json.Unmarshal(logs.Bytes(), &logged) != nil || logged["cache_write_tokens"] != float64(200) || logged["complete"] != true {
		t.Fatal(logs.String())
	}
	cost, ok := logged["estimated_usd"].(float64)
	if !ok || math.Abs(cost-0.000038) > 1e-12 {
		t.Fatal(logged)
	}
}
func TestAnthropicScanAdapterUsesCallerPromptAndNeutralErrors(t *testing.T) {
	for _, fail := range []bool{false, true} {
		calls := 0
		c := nativeTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["system"] != "scan validator rules" || body["max_tokens"] != float64(600) {
				t.Error("scan prompt or cap was replaced")
			}
			if fail {
				w.WriteHeader(400)
				io.WriteString(w, "anthropic claude private error")
				return
			}
			io.WriteString(w, `{"content":[{"type":"text","text":"{\"ticker\":\"NVDA\"}"}],"stop_reason":"end_turn","usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":10,"cache_creation_input_tokens":30}}`)
		})
		result, usage, err := (&AnthropicCommenter{client: c}).CompleteJSONBounded(context.Background(), "scan validator rules", nativeMessages, 600)
		if calls != 1 || (err != nil) != fail {
			t.Fatal(calls, err)
		}
		if fail {
			if result != nil || strings.Contains(err.Error(), "anthropic") || strings.Contains(err.Error(), "claude") {
				t.Fatal(result, err)
			}
		} else if result["ticker"] != "NVDA" || !usage.Valid || usage.PromptTokens != 140 || usage.CompletionTokens != 20 || usage.CostUSD == nil {
			t.Fatal(result, usage, err)
		}
	}
}

func TestAnthropicCancellationAndBounds(t *testing.T) {
	closed := make(chan struct{})
	started := make(chan struct{})
	c := nativeTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(closed)
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	_, _, err := c.CompleteJSONBounded(ctx, "s", nativeMessages, 32<<10, 512, scanCommentSchema)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("upstream did not cancel")
	}
	c = nativeTestClient(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid request reached upstream") })
	if _, _, err := c.CompleteJSONBounded(context.Background(), "long", nativeMessages, 1, 512, scanCommentSchema); err == nil {
		t.Fatal("input bound missing")
	}
	if _, _, err := c.CompleteJSONBounded(context.Background(), "s", nativeMessages, 32<<10, 0, scanCommentSchema); err == nil {
		t.Fatal("output bound missing")
	}
	delete(c.app.Env, "ANTHROPIC_API_KEY")
	if c.Configured() {
		t.Fatal("unset key enabled paid analysis")
	}
	if _, _, err := c.CompleteJSONBounded(context.Background(), "s", nativeMessages, 32<<10, 512, scanCommentSchema); err == nil {
		t.Fatal("unset key sent a request")
	}
	if AnthropicCost("unpriced", AnthropicUsage{}) != nil {
		t.Fatal("invented tariff")
	}
}
func TestAnthropicErrorsAreBoundedAndNeutral(t *testing.T) {
	c := nativeTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "private account detail")
	})
	_, _, err := c.CompleteJSONBounded(context.Background(), "s", nativeMessages, 32<<10, 512, scanCommentSchema)
	var upstream *UpstreamError
	if !errors.As(err, &upstream) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
	// User-supplied native endpoints remain excluded from the OpenAI-compatible BYOK protocol.
	_, err = New(c.app).PrepareMessages(nativeMessages, map[string]any{"baseUrl": "https://api.anthropic.com/v1", "apiKey": "user-key", "model": anthropicDefaultModel})
	if err == nil {
		t.Fatal("BYOK protocol guard removed")
	}
	for _, lang := range []core.Language{core.English, core.Chinese} {
		copy := strings.ToLower(core.ErrorText(lang, err))
		for _, brand := range []string{"anthropic", "claude", "openrouter", "openai", "chatgpt", "deepseek", "深度求索"} {
			if strings.Contains(copy, brand) {
				t.Fatalf("%s copy names %q: %s", lang, brand, copy)
			}
		}
	}
}

func TestCommentRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"", 2 * time.Second}, {"invalid", 2 * time.Second}, {"0", 0}, {"-1", 0}, {"2", 2 * time.Second}, {"999999999", 5 * time.Second},
		{now.Add(3 * time.Second).Format(http.TimeFormat), 3 * time.Second},
		{now.Add(time.Minute).Format(http.TimeFormat), 5 * time.Second},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0},
	} {
		if got := commentRetryAfter(tc.value, now); got != tc.want {
			t.Errorf("%q: got %v want %v", tc.value, got, tc.want)
		}
	}
}
