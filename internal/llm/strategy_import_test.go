package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/llm"
	"kairotrade/internal/strategy/importer"
)

var _ importer.Model = (*llm.StrategyImporter)(nil)

func TestStrategyImportAdapter(t *testing.T) {
	for _, tc := range []struct{ override, paid, want string }{
		{"", "", ""}, {"", "paid-model", "paid-model"}, {"import-model", "paid-model", "import-model"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			calls := 0
			wantModel := ""
			app := importTestApp(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Fatal("invalid body")
				}
				if body["model"] != wantModel || body["system"] != "import prompt" || body["max_tokens"] != float64(8192) {
					t.Error(body)
				}
				format := core.Object(core.Object(body["output_config"])["format"])
				if core.Object(format["schema"])["additionalProperties"] != false {
					t.Error(format)
				}
				messages := body["messages"].([]any)
				if core.Object(messages[0])["content"] != "script data" {
					t.Error(messages)
				}
				io.WriteString(w, `{"content":[{"type":"text","text":"{\"definition\":null,\"unsupported\":[]}"}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":10}}`)
			})
			app.Env["ANTHROPIC_MODEL"] = tc.paid
			app.Env["STRATEGY_IMPORT_MODEL"] = tc.override
			baseline := llm.NewAnthropic(app).Model()
			wantModel = baseline
			if tc.override != "" {
				wantModel = tc.override
			}
			var logs bytes.Buffer
			app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			adapter := llm.NewStrategyImporter(app)
			result, err := adapter.CompleteJSON(context.Background(), "import prompt", "script data", map[string]any{"type": "object", "additionalProperties": false})
			if err != nil || result["unsupported"] == nil || calls != 1 {
				t.Fatal(result, err, calls)
			}

			if llm.NewAnthropic(app).Model() != baseline {
				t.Fatal("import override leaked into a fresh client")
			}
			var usage map[string]any
			if json.Unmarshal(logs.Bytes(), &usage) != nil || usage["route"] != "strategy_import" {
				t.Fatal(logs.String())
			}
		})
	}
}
func TestStrategyImportUnavailable(t *testing.T) {
	app := importTestApp(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		io.WriteString(w, "private vendor and model identity")
	})
	adapter := llm.NewStrategyImporter(app)
	_, err := adapter.CompleteJSON(context.Background(), "s", "u", nil)
	if err == nil || err.Error() != "strategy import unavailable" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = adapter.CompleteJSON(ctx, "s", "u", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	delete(app.Env, "ANTHROPIC_API_KEY")
	_, err = adapter.CompleteJSON(context.Background(), "s", "u", nil)
	if err == nil || strings.Contains(err.Error(), "vendor") {
		t.Fatal(err)
	}
}

func TestStrategyImportTerminalStopsAndUnavailable(t *testing.T) {
	for _, tc := range []struct{ stop, code string }{{"max_tokens", "too_large"}, {"refusal", "not_translated"}} {
		t.Run(tc.stop, func(t *testing.T) {
			calls := 0
			app := importTestApp(func(w http.ResponseWriter, r *http.Request) {
				calls++
				json.NewEncoder(w).Encode(map[string]any{"stop_reason": tc.stop, "content": []any{map[string]any{"type": "text", "text": "private vendor model text"}}, "usage": map[string]any{"input_tokens": 20, "output_tokens": 10}})
			})
			adapter := llm.NewStrategyImporter(app)
			result, err := importer.Import(context.Background(), adapter, "strategy(\"T\")\nstrategy.entry(\"L\",strategy.long)")
			raw, _ := json.Marshal(result)
			if err != nil || len(result.Problems) != 1 || result.Problems[0].Code != tc.code || calls != 1 || strings.Contains(string(raw), "private") {
				t.Fatal(result, err, calls)
			}
		})
	}
	app := importTestApp(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		io.WriteString(w, "private upstream text")
	})
	adapter := llm.NewStrategyImporter(app)
	script := "strategy(\"T\")\nstrategy.entry(\"L\",strategy.long)"
	for _, configured := range []bool{true, false} {
		if !configured {
			delete(app.Env, "ANTHROPIC_API_KEY")
		}
		_, err := importer.Import(context.Background(), adapter, script)
		if !errors.Is(err, importer.ErrUnavailable) || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := importer.Import(ctx, adapter, script)
	if !errors.Is(err, importer.ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// The transport invokes only a fixture handler; no network or API key is used.
type importFixtureTransport struct{ handler http.HandlerFunc }

func (t importFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	t.handler(recorder, req)
	return recorder.Result(), nil
}
func importTestApp(handler http.HandlerFunc) *core.App {
	return &core.App{Env: map[string]string{"ANTHROPIC_API_KEY": "fixture-key"}, Client: &http.Client{Transport: importFixtureTransport{handler}}}
}
