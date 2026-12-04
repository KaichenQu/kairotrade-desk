package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/internal/strategy"
)

type importRouteTransport func(*http.Request) (*http.Response, error)

func (f importRouteTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestConfiguredStrategyImportRoute(t *testing.T) {
	script, err := os.ReadFile("../../third_party/capital41/Capital41_Core_Strategy_v2.pine")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("../../internal/strategy/importer/testdata/core-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, failModel := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "unavailable"}[failModel], func(t *testing.T) {
			var logs bytes.Buffer
			app := &core.App{Env: map[string]string{"OWNER_USER_ID": "owner", "ANTHROPIC_API_KEY": "fixture", "SUPABASE_URL": "https://store.test", "SUPABASE_SERVICE_ROLE_KEY": "fixture"}, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
			app.Env["APCA_API_KEY_ID"] = "fixture"
			app.Env["APCA_API_SECRET_KEY"] = "fixture"
			app.Cache = core.NewCache("")
			defer app.Cache.Close()
			modelCalls, inserts := 0, 0
			app.Client = &http.Client{Transport: importRouteTransport(func(r *http.Request) (*http.Response, error) {
				respond := func(status int, value any) (*http.Response, error) {
					raw, _ := json.Marshal(value)
					return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw))}, nil
				}
				if r.URL.Host == "store.test" {
					if r.Method == "GET" {
						return respond(200, []any{})
					}
					inserts++
					var row map[string]any
					_ = json.NewDecoder(r.Body).Decode(&row)
					if row["status"] != "draft" || row["visibility"] != "private" || row["owner_user_id"] != "owner" {
						t.Error(row)
					}
					row["id"] = "draft-id"
					return respond(201, []any{row})
				}
				modelCalls++
				if failModel {
					return respond(400, map[string]string{"error": "Claude private model output"})
				}
				var request map[string]any
				if json.NewDecoder(r.Body).Decode(&request) != nil {
					t.Error("model request")
				}
				schema := core.Object(core.Object(core.Object(request["output_config"])["format"])["schema"])
				variants := core.Object(core.Object(schema["properties"])["definition"])["anyOf"].([]any)
				properties := core.Object(core.Object(variants[0])["properties"])
				var answer map[string]any
				_ = json.Unmarshal(fixture, &answer)
				definition := core.Object(answer["definition"])
				// Only schema-declared fields are included in the fixture response.
				for key := range definition {
					if _, allowed := properties[key]; !allowed {
						delete(definition, key)
					}
				}
				encoded, _ := json.Marshal(answer)
				return respond(200, map[string]any{"content": []any{map[string]any{"type": "text", "text": string(encoded)}}, "stop_reason": "end_turn", "usage": map[string]int{"input_tokens": 20, "output_tokens": 10}})
			})}
			service := strategy.New(app, nil)
			configureStrategyImport(app, service)
			mux := http.NewServeMux()
			service.Register(mux)
			raw, _ := json.Marshal(map[string]string{"script": string(script)})
			req := httptest.NewRequest("POST", "/api/strategies/import", bytes.NewReader(raw))
			req = req.WithContext(core.WithUser(req.Context(), core.User{ID: "owner"}))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if failModel {
				if w.Code != 503 || inserts != 0 {
					t.Fatal(w.Code, w.Body.String(), inserts)
				}
			} else {
				if w.Code != 200 || modelCalls != 1 || inserts != 1 {
					t.Fatal(w.Code, w.Body.String(), modelCalls, inserts)
				}
				var response struct {
					Strategy struct{ Name, Status, Visibility string }
					Rules    []strategy.Rule
				}
				if json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Strategy.Name != "C41 Core Strategy v2" || response.Strategy.Status != "draft" || response.Strategy.Visibility != "private" || len(response.Rules) == 0 {
					t.Fatal(w.Body.String())
				}
			}
			for _, private := range []string{"claude", "anthropic", "private model output", strings.ToLower(string(script))} {
				if strings.Contains(strings.ToLower(w.Body.String()), private) || strings.Contains(strings.ToLower(logs.String()), private) {
					t.Fatal("model text leaked")
				}
			}
		})
	}
}
