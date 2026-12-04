package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
)

type paidTransport func(*http.Request) (*http.Response, error)

func (f paidTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativePaidCommenterExecutionAndServedIdentity(t *testing.T) {
	for _, mode := range []string{"complete", "unconfigured", "budget_exceeded", "failed", "vendor_reply", "unpriced"} {
		t.Run(mode, func(t *testing.T) {
			_, f, source := fixtureService(t)
			var fixture struct{ Comment map[string]any }
			raw, err := os.ReadFile("../llm/testdata/scan_comment.json")
			if err != nil || json.Unmarshal(raw, &fixture) != nil {
				t.Fatal("reply fixture", err)
			}
			fixture.Comment["ticker"] = "TTEK"
			if mode == "vendor_reply" {
				fixture.Comment["comment_zh"] = "Claude haiku 分析"
			}
			var logs bytes.Buffer
			f.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			f.app.Env["ANTHROPIC_API_KEY"] = "fixture-key"
			if mode == "unconfigured" {
				delete(f.app.Env, "ANTHROPIC_API_KEY")
			}
			if mode == "unpriced" {
				f.app.Env["ANTHROPIC_MODEL"] = "unpriced-override"
			}
			if mode == "budget_exceeded" {
				f.paidCost = PaidMonthlyBudgetUSD
			}
			calls := 0
			base := f.app.Client.Transport
			f.app.Client.Transport = paidTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.anthropic.com" {
					return base.RoundTrip(r)
				}
				calls++
				if mode == "failed" {
					return nil, errors.New("anthropic claude private failure")
				}
				var request map[string]any
				if json.NewDecoder(r.Body).Decode(&request) != nil || request["system"] != commentSystem || request["max_tokens"] != float64(CommentOutputTokens) {
					t.Error("scan rules or cap missing from native request")
				}
				if mode == "complete" {
					messages, _ := json.Marshal(request["messages"])
					requestBytes, _ := json.Marshal(request)
					output, _ := json.Marshal(fixture.Comment)
					t.Logf("comment_input_text_bytes=%d request_bytes=%d output_json_bytes=%d", len(commentSystem)+len(core.String(core.Object(core.Array(request["messages"])[0])["content"])), len(requestBytes), len(output))
					if !bytes.Contains(messages, []byte("TTEK")) {
						t.Error("candidate missing")
					}
					model, _ := request["model"].(string)
					input := llm.AnthropicCost(model, llm.AnthropicUsage{InputTokens: 1})
					outputPrice := llm.AnthropicCost(model, llm.AnthropicUsage{OutputTokens: 1})
					// The scan budget and the native client must price the model sent in this request.
					if input == nil || outputPrice == nil || math.Abs(*input*1e6-PaidInputUSDPerMillion) > 1e-12 || math.Abs(*outputPrice*1e6-PaidOutputUSDPerMillion) > 1e-12 {
						t.Error("scan tariff differs from the called model")
					}
				}
				text, _ := json.Marshal(fixture.Comment)
				body, _ := json.Marshal(map[string]any{"model": "claude-haiku-5-5", "content": []any{map[string]any{"type": "text", "text": string(text)}}, "stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 100, "output_tokens": 20, "cache_read_input_tokens": 10, "cache_creation_input_tokens": 30}})
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
			})
			var paid Commenter
			client := llm.NewAnthropicCommenter(f.app)
			if client.Configured() {
				paid = client
			}
			s := New(f.app, source, paid)
			s.now = func() time.Time { return sampleRun(t).GeneratedAt }

			if (mode == "unconfigured" || mode == "unpriced") && s.paid != nil {
				t.Fatal("typed nil reached scan")
			}
			s.free = &fakeCommenter{reply: goodReply(), usage: llm.Usage{Valid: true, PromptTokens: 100, CompletionTokens: 20}}
			day, _ := ParseDate("2026-11-11")
			run, err := s.Execute(context.Background(), day, "final")
			if err != nil || len(run.Rows) != 1 || run.Rows[0].Free == nil {
				t.Fatal(run, err)
			}
			wantStatus, wantCalls := mode, 0
			switch mode {
			case "complete":
				wantCalls = 1
			case "failed":
				wantStatus, wantCalls = "partial", 2
			case "vendor_reply":
				wantStatus, wantCalls = "partial", 1
			case "unpriced":
				wantStatus = "unconfigured"
			}
			if run.Paid.Status != wantStatus || calls != wantCalls || (run.Rows[0].Paid != nil) != (mode == "complete") {
				t.Fatal(run.Paid, calls, run.Rows[0].Paid)
			}
			if mode == "complete" {
				want := llm.AnthropicCost("claude-haiku-5-5", llm.AnthropicUsage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 10, CacheWriteTokens: 30})
				if math.Abs(run.Paid.Cost-*want) > 1e-12 || math.Abs(f.paidCost-*want) > 1e-12 || run.Paid.PromptTokens != 140 {
					t.Fatal(run.Paid, f.paidCost, *want)
				}
			}
			stored, _ := json.Marshal(f.saved)
			if strings.Contains(strings.ToLower(string(stored)), "claude") {
				t.Fatal("native metadata reached stored row")
			}
			f.run = runRecord(run)
			for _, plan := range []string{"basic", "pro", "max"} {
				f.app.CurrentPlan = func(context.Context, string) (string, error) { return plan, nil }
				w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
				var body map[string]any
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
					t.Fatal(w.Code, w.Body.String())
				}
				row := core.Object(core.Array(body["candidates"])[0])
				wantComment, wantModel := run.Rows[0].Free.Text, core.ModelKairoLow
				if mode == "complete" && plan != "basic" {
					wantComment, wantModel = run.Rows[0].Paid.Text, core.ModelKairoHigh
				}
				if row["comment"] != wantComment || body["commentModel"] != wantModel {
					t.Fatal(plan, body)
				}
				if privateModelName.MatchString(w.Body.String()) {
					t.Fatal("private name in reply", w.Body.String())
				}
			}
			if privateModelName.MatchString(logs.String()) {
				t.Fatal("private name in info logs", logs.String())
			}
		})
	}
}

func TestNativePaidCommentRetryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, stop, retryAfter string
		status, calls          int
		wait                   time.Duration
		cancelWait             bool
	}{
		{name: "bad_request", status: 400, calls: 1},
		{name: "unauthorized", status: 401, calls: 1},
		{name: "forbidden", status: 403, calls: 1},
		{name: "refusal", stop: "refusal", calls: 1},
		{name: "max_tokens", stop: "max_tokens", calls: 1},
		{name: "rate_limit", status: 429, retryAfter: "3", calls: 2, wait: 3 * time.Second},
		{name: "rate_limit_default", status: 429, calls: 2, wait: 2 * time.Second},
		{name: "overload", status: 529, retryAfter: "1", calls: 2, wait: time.Second},
		{name: "overload_default", status: 529, calls: 2, wait: 2 * time.Second},
		{name: "retry_cap", status: 429, retryAfter: "120", calls: 2, wait: 5 * time.Second},
		{name: "canceled_wait", status: 529, calls: 1, wait: 2 * time.Second, cancelWait: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, f, source := fixtureService(t)
			f.app.Env["ANTHROPIC_API_KEY"] = "fixture-key"
			base := f.app.Client.Transport
			calls := 0
			waits := []time.Duration{}
			f.app.Client.Transport = paidTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "api.anthropic.com" {
					return base.RoundTrip(r)
				}
				calls++
				if calls == 1 && tc.status != 0 {
					header := make(http.Header)
					if tc.retryAfter != "" {
						header.Set("Retry-After", tc.retryAfter)
					}
					return &http.Response{StatusCode: tc.status, Header: header, Body: io.NopCloser(strings.NewReader("private provider error"))}, nil
				}
				if calls == 2 && (len(waits) != 1 || waits[0] != tc.wait) {
					t.Error("second request preceded backoff", waits)
				}
				stop := "end_turn"
				if calls == 1 && tc.stop != "" {
					stop = tc.stop
				}
				text, _ := json.Marshal(goodReply())
				body, _ := json.Marshal(map[string]any{"stop_reason": stop, "content": []any{map[string]any{"type": "text", "text": string(text)}}, "usage": map[string]any{"input_tokens": 100, "output_tokens": 20}})
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
			})
			s := New(f.app, source, llm.NewAnthropicCommenter(f.app))
			s.now = func() time.Time { return sampleRun(t).GeneratedAt }
			s.sleep = func(_ context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				if tc.cancelWait {
					return context.Canceled
				}
				return nil
			}
			day, _ := ParseDate("2026-11-11")
			run, err := s.Execute(context.Background(), day, "final")
			if err != nil || calls != tc.calls || f.reserveCalls != tc.calls || f.settleCalls != tc.calls {
				t.Fatal(run, err, calls, f.reserveCalls, f.settleCalls)
			}
			if tc.wait == 0 && len(waits) != 0 || tc.wait > 0 && (len(waits) != 1 || waits[0] != tc.wait) {
				t.Fatal("retry waits", waits)
			}
			if (run.Rows[0].Paid != nil) != (tc.calls == 2) {
				t.Fatal(run.Rows[0].Paid)
			}
		})
	}
}

func TestScanCommentModelUsesOneTierForTheWholeRun(t *testing.T) {
	for _, status := range []string{"complete", "partial", "unconfigured", "budget_exceeded", "budget_exhausted", "failed"} {
		for _, plan := range []string{"pro", "max", "basic"} {
			t.Run(status+"/"+plan, func(t *testing.T) {
				s, f, _ := fixtureService(t)
				run := sampleRun(t)
				run.Paid.Status = status
				second := run.Rows[0]
				second.Ticker = "FIXTURE"
				second.Free = &Comment{Quality: "B", Catalyst: "fixture", RiskFlags: []string{}, Text: "等待量能确认"}
				second.Paid = nil
				if status == "complete" {
					second.Paid = &Comment{Quality: "A", Catalyst: "fixture", RiskFlags: []string{}, Text: "关注回踩表现"}
				}
				run.Rows = append(run.Rows, second)
				f.run = runRecord(run)
				f.app.CurrentPlan = func(context.Context, string) (string, error) { return plan, nil }
				w := apiResponse(t, s, "/api/scan?lang=zh", "alice")
				var body map[string]any
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
					t.Fatal(w.Code, w.Body.String())
				}
				rows := core.Array(body["candidates"])
				if len(rows) != 2 {
					t.Fatal(body)
				}
				paid := status == "complete" && plan != "basic"
				wantModel := core.ModelKairoLow
				if paid {
					wantModel = core.ModelKairoHigh
				}
				if body["commentModel"] != wantModel {
					t.Fatal(body)
				}
				for i, row := range rows {
					want := run.Rows[i].Free
					if paid {
						want = run.Rows[i].Paid
					}
					if core.Object(row)["comment"] != want.Text {
						t.Fatal(i, row, want.Text)
					}
					if _, ok := core.Object(row)["commentModel"]; ok {
						t.Fatal("per-row model field")
					}
				}
			})
		}
	}
}
