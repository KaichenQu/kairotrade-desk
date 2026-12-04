package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"kairotrade/internal/core"
)

const reasoningOnlyStream = "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"step\"}}]}\n\n" +
	"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"more\"},\"finish_reason\":\"length\"}]}\n\n" +
	"data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":4096,\"completion_tokens_details\":{\"reasoning_tokens\":4096}}}\n\n" +
	"data: [DONE]\n\n"

const filteredStream = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"content_filter\"}]}\n\n" +
	"data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":1}}\n\n" +
	"data: [DONE]\n\n"

func meteredFixture(t *testing.T, c *Client, ctx context.Context, onText func(string)) (Usage, error) {
	t.Helper()
	prepared, err := c.PrepareMessages([]any{map[string]any{"role": "user", "content": "question"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.StreamPreparedMetered(ctx, httptest.NewRecorder(), "system", prepared, 4096, onText)
}

func TestMeteredStreamEndsCleanlyWithReasoningOnly(t *testing.T) {
	for _, tc := range []struct {
		name, stream, finish                       string
		output, reasoning, events, reasoningDeltas int
	}{
		{"length", reasoningOnlyStream, "length", 4096, 4096, 3, 2},
		{"content_filter", filteredStream, "content_filter", 1, -1, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			c := fakeClient(func(r *http.Request) (*http.Response, error) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				return response(tc.stream), nil
			})
			ctx, stats := WithStreamStats(context.Background())
			texts := 0
			usage, err := meteredFixture(t, c, ctx, func(string) { texts++ })
			if err != nil || !usage.Valid || texts != 0 {
				t.Fatal(usage, err, texts)
			}
			want := StreamStats{Finish: tc.finish, Events: tc.events, ReasoningDeltas: tc.reasoningDeltas, OutputTokens: tc.output, ReasoningTokens: tc.reasoning}
			if *stats != want {
				t.Fatal(*stats, want)
			}
			// The streaming path has no thinking control, so reasoning can spend the whole output cap (#193).
			if _, ok := body["thinking"]; ok || body["max_tokens"] != float64(4096) {
				t.Fatal(body)
			}
		})
	}
}

func TestStreamIgnoredShapesYieldNoText(t *testing.T) {
	usage := "data: {\"created\":1792468800,\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"prompt_cache_hit_tokens\":3,\"prompt_cache_miss_tokens\":8,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n"
	// The parser reads only delta.content strings; these shapes carry text the client never sees.
	for _, event := range []string{
		`{"choices":[{"message":{"content":"hidden"}}]}`,
		`{"choices":[{"text":"hidden"}]}`,
		`{"choices":[{"delta":{"content":[{"type":"text","text":"hidden"}]}}]}`,
	} {
		c := fakeClient(func(*http.Request) (*http.Response, error) { return response("data: " + event + "\n\n" + usage), nil })
		texts := 0
		if _, err := meteredFixture(t, c, context.Background(), func(string) { texts++ }); err != nil || texts != 0 {
			t.Fatal(event, err, texts)
		}
	}
}

func TestStreamErrorBodiesDoNotEndCleanly(t *testing.T) {
	for _, body := range []string{`{"error":{"message":"x"}}`, `data: {"error":{"message":"x"}}` + "\n\n"} {
		c := fakeClient(func(*http.Request) (*http.Response, error) { return response(body), nil })
		if _, err := meteredFixture(t, c, context.Background(), nil); err == nil {
			t.Fatal("metered", body)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
		external := New(&core.App{Env: map[string]string{"NODE_ENV": "development"}, Client: server.Client()})
		prepared, err := external.PrepareMessages(nil, map[string]any{"baseUrl": server.URL, "apiKey": "fake", "model": "m"})
		if err != nil {
			t.Fatal(err)
		}
		if err := external.StreamPreparedExternal(context.Background(), httptest.NewRecorder(), "", prepared, nil); err == nil {
			t.Fatal("external", body)
		}
		server.Close()
	}
}

func TestWithoutThinkingAppliesToStreams(t *testing.T) {
	var body map[string]any
	c := fakeClient(func(r *http.Request) (*http.Response, error) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		return response(reasoningOnlyStream), nil
	})
	if _, err := meteredFixture(t, c, context.Background(), nil); err != nil || body["thinking"] != nil {
		t.Fatal(body, err)
	}
	if _, err := meteredFixture(t, c.WithoutThinking(), context.Background(), nil); err != nil || core.Object(body["thinking"])["type"] != "disabled" {
		t.Fatal(body, err)
	}
}
