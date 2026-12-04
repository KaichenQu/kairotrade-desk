package strategy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestStoreReplayThroughOptionalColumnAndAtomicPayload(t *testing.T) {
	for _, column := range []string{"absent", "null", "present", "malformed"} {
		t.Run(column, func(t *testing.T) {
			through := time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC)
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/rest/v1/strategy_signals":
					if r.URL.Query().Get("select") != "*" {
						t.Error("an unmigrated database must not require the new column", r.URL)
					}
					row := map[string]any{"id": "held", "strategy_id": "strategy", "symbol": "QQQ", "direction": "long", "status": "open", "signal_at": "2026-11-10T15:00:00Z", "entry_at": "2026-11-10T15:00:00Z", "reference_price": 100, "entry_price": 100, "stop_price": 98, "target_price": 104}
					switch column {
					case "null":
						row["replay_through"] = nil
					case "present":
						row["replay_through"] = through
					case "malformed":
						row["replay_through"] = "not-a-time"
					}
					_ = json.NewEncoder(w).Encode([]any{row})
				case "/rest/v1/rpc/apply_strategy_run":
					writes++
					var body struct {
						Payload []struct {
							Signals []map[string]json.RawMessage `json:"signals"`
						} `json:"payload"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Payload) != 1 || len(body.Payload[0].Signals) != 1 {
						t.Error(body, err)
						return
					}
					signal := body.Payload[0].Signals[0]
					var got time.Time
					if json.Unmarshal(signal["replay_through"], &got) != nil || !got.Equal(through) || string(signal["stop_price"]) != "98" || string(signal["status"]) != "\"open\"" {
						t.Error("boundary and signal must share the RPC payload", signal)
					}
					w.WriteHeader(204)
				default:
					t.Error(r.URL)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			store := NewStore(&core.App{Client: server.Client(), Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "fixture"}})
			rows, err := store.History(context.Background(), "strategy", through.Add(-24*time.Hour))
			if column == "malformed" {
				if err != ErrUnavailable {
					t.Fatal(rows, err)
				}
				return
			}
			if err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			if column == "present" {
				if rows[0].replayThrough == nil || !rows[0].replayThrough.Equal(through) {
					t.Fatal(rows)
				}
			} else if rows[0].replayThrough != nil {
				t.Fatal("missing column is an unknown boundary", rows)
			}
			raw, _ := json.Marshal(rows[0])
			if strings.Contains(string(raw), "replay_through") {
				t.Fatal("private storage metadata leaked into public signal JSON", string(raw))
			}
			rows[0].replayThrough = &through
			if err := store.Save(context.Background(), []RunUpdate{{StrategyID: "strategy", Signals: rows}}); err != nil || writes != 1 {
				t.Fatal(err, writes)
			}
		})
	}
}
