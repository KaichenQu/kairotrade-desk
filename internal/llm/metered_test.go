package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMeteredStreamRequiresFinalUsageAndDone(t *testing.T) {
	for _, tc := range []struct {
		name, suffix string
		valid        bool
	}{
		{"valid", "data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n", true},
		{"missing usage", "data: [DONE]\n\n", false},
		{"missing done", "data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":2}}\n\n", false},
		{"invalid cache total", "data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":9,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			client := fakeClient(func(r *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				return response("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\n" + tc.suffix), nil
			})
			prepared, err := client.PrepareMessages([]any{map[string]any{"role": "user", "content": "question"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			usage, err := client.StreamPreparedMetered(context.Background(), httptest.NewRecorder(), "system", prepared, 1024, nil)
			if (err == nil) != tc.valid {
				t.Fatal(usage, err)
			}
			if tc.valid && (!usage.Valid || usage.CacheHitTokens != 3 || usage.CacheMissTokens != 8) {
				t.Fatal(usage)
			}
			if body["max_tokens"] != float64(1024) || !strings.Contains(stringify(body["stream_options"]), "include_usage") {
				t.Fatal(body)
			}
		})
	}
}

func TestMeteredStreamKeepsParsedUsageWhenCancelledBeforeDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := fakeClient(func(r *http.Request) (*http.Response, error) {
		reader, writer := io.Pipe()
		go func() {
			_, _ = writer.Write([]byte("data: {\"created\":1792468800,\"choices\":[{\"delta\":{\"content\":\"answer\"}}],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":2}}\n\n"))
			<-r.Context().Done()
			_ = writer.CloseWithError(r.Context().Err())
		}()
		return &http.Response{StatusCode: 200, Body: reader, Header: make(http.Header)}, nil
	})
	prepared, err := client.PrepareMessages([]any{map[string]any{"role": "user", "content": "question"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The text callback runs after the chunk's usage was parsed; cancelling there leaves [DONE] unread.
	usage, err := client.StreamPreparedMetered(ctx, httptest.NewRecorder(), "system", prepared, 1024, func(string) { cancel() })
	if !errors.Is(err, context.Canceled) || !usage.Valid || usage.PromptTokens != 11 || usage.CompletionTokens != 2 {
		t.Fatal(usage, err)
	}
}

func stringify(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}
