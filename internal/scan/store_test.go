package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type storeFixture struct {
	app                               *core.App
	saved                             map[string]any
	run                               map[string]any
	history                           []Run
	fail                              bool
	calls                             int
	exists                            bool
	freeCost, paidCost                float64
	charges                           map[string]float64
	chargeTiers                       map[string]string
	failReserve, failSettle, failSave bool
	reserveCalls, settleCalls         int
}

func newStoreFixture(t *testing.T) *storeFixture {
	t.Helper()
	f := &storeFixture{charges: map[string]float64{}, chargeTiers: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		if r.Header.Get("apikey") != "service-fixture" || r.Header.Get("Authorization") != "Bearer service-fixture" {
			t.Error("service-role auth")
		}
		if f.fail {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"PGRST205"}`)
			return
		}
		switch r.URL.Path {
		case "/rest/v1/rpc/scan_month_cost":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["p_month"] != "2026-11-01" {
				t.Error("month query", request, err)
			}
			json.NewEncoder(w).Encode(map[string]any{"free": f.freeCost, "paid": f.paidCost})
		case "/rest/v1/rpc/reserve_scan_comment":
			f.reserveCalls++
			if f.failReserve {
				w.WriteHeader(503)
				return
			}
			var body struct {
				Tier   string  `json:"p_tier"`
				Cost   float64 `json:"p_cost"`
				Budget float64 `json:"p_budget"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			spent := &f.freeCost
			if body.Tier == "paid" {
				spent = &f.paidCost
			}
			if *spent+body.Cost > body.Budget {
				fmt.Fprint(w, "null")
				return
			}
			id := fmt.Sprintf("charge-%d", f.reserveCalls)
			f.charges[id] = body.Cost
			f.chargeTiers[id] = body.Tier
			*spent += body.Cost
			json.NewEncoder(w).Encode(id)
		case "/rest/v1/rpc/settle_scan_comment":
			f.settleCalls++
			if f.failSettle {
				w.WriteHeader(503)
				return
			}
			var body struct {
				ID   string  `json:"p_id"`
				Cost float64 `json:"p_cost"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			spent := &f.freeCost
			if f.chargeTiers[body.ID] == "paid" {
				spent = &f.paidCost
			}
			*spent += body.Cost - f.charges[body.ID]
			f.charges[body.ID] = body.Cost
			w.WriteHeader(204)
		case "/rest/v1/rpc/replace_scan_run":
			if f.failSave {
				w.WriteHeader(503)
				return
			}
			var req struct {
				Payload map[string]any `json:"payload"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			f.saved = req.Payload
			f.run = map[string]any{}
			for key, value := range req.Payload["run"].(map[string]any) {
				f.run[key] = value
			}
			f.run["scan_candidates"] = req.Payload["candidates"]
			f.exists = true
			w.WriteHeader(204)
		case "/rest/v1/scan_runs":
			switch r.URL.Query().Get("select") {
			case "trade_date":
				if f.history == nil {
					fmt.Fprint(w, `[{"trade_date":"2026-11-11"},{"trade_date":"2026-11-11"},{"trade_date":"2026-11-10"}]`)
				} else {
					dates := []map[string]string{}
					for _, run := range f.history {
						dates = append(dates, map[string]string{"trade_date": run.TradeDate})
					}
					sort.Slice(dates, func(i, j int) bool { return dates[i]["trade_date"] > dates[j]["trade_date"] })
					if len(dates) > 60 {
						dates = dates[:60]
					}
					json.NewEncoder(w).Encode(dates)
				}
			case "generated_at":
				date := strings.TrimPrefix(r.URL.Query().Get("trade_date"), "eq.")
				phase := strings.TrimPrefix(r.URL.Query().Get("phase"), "eq.")
				if f.exists && f.run != nil && f.run["trade_date"] == date && f.run["phase"] == phase {
					json.NewEncoder(w).Encode([]map[string]any{{"generated_at": f.run["generated_at"]}})
				} else {
					fmt.Fprint(w, `[]`)
				}
			case "id":
				generation := strings.TrimPrefix(r.URL.Query().Get("generated_at"), "eq.")
				date := strings.TrimPrefix(r.URL.Query().Get("trade_date"), "eq.")
				phase := strings.TrimPrefix(r.URL.Query().Get("phase"), "eq.")
				matches := f.run == nil || (f.run["trade_date"] == date && f.run["phase"] == phase)
				if f.exists && matches && (generation == "" || f.run["generated_at"] == generation) {
					fmt.Fprint(w, `[{"id":"fixture"}]`)
				} else {
					fmt.Fprint(w, `[]`)
				}
			default:
				if r.URL.Query().Get("order") != "trade_date.desc,phase.asc" || r.URL.Query().Get("scan_candidates.order") != "rank.asc" {
					t.Error(r.URL.Query())
				}
				if f.history != nil {
					q := r.URL.Query().Get("trade_date")
					if !strings.HasPrefix(q, "lte.") {
						t.Error("nearest earlier query", q)
					}
					runs := append([]Run(nil), f.history...)
					sort.Slice(runs, func(i, j int) bool {
						if runs[i].TradeDate != runs[j].TradeDate {
							return runs[i].TradeDate > runs[j].TradeDate
						}
						return runs[i].Phase < runs[j].Phase
					})
					found := []any{}
					for _, run := range runs {
						if run.TradeDate <= strings.TrimPrefix(q, "lte.") {
							found = append(found, runRecord(run))
							break
						}
					}
					json.NewEncoder(w).Encode(found)
				} else if f.run == nil {
					fmt.Fprint(w, `[]`)
				} else {
					json.NewEncoder(w).Encode([]any{f.run})
				}
			}
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	f.app = &core.App{Env: map[string]string{"SUPABASE_URL": server.URL, "SUPABASE_SERVICE_ROLE_KEY": "service-fixture", "FINNHUB_API_KEY": "fixture", "APCA_API_KEY_ID": "fixture", "APCA_API_SECRET_KEY": "fixture"}, Cache: core.NewCache(""), Client: server.Client()}
	t.Cleanup(func() { f.app.Cache.Close() })
	return f
}
func sampleRun(t *testing.T) Run {
	t.Helper()
	c, _ := Evaluate(inputs(t)[0])
	c.Input.Today.Time = time.Date(2026, 11, 11, 5, 0, 0, 0, time.UTC)
	return Run{TradeDate: "2026-11-11", Phase: "final", Feed: "delayed_sip", GeneratedAt: time.Date(2026, 11, 11, 21, 20, 4, 0, time.UTC), Excluded: []Excluded{{"HES", "locked"}}, ExcludedCounts: map[string]int{"locked": 100}, Coverage: Coverage{40, 4960}, Rows: []Row{{Candidate: *c, Free: &Comment{Quality: "A", Catalyst: "known", RiskFlags: []string{"财报临近"}, Text: "等待触发"}, Paid: &Comment{Quality: "B", Catalyst: "paid catalyst", RiskFlags: []string{"止损区间较宽"}, Text: "波动仍需观察"}}}, Free: TierUsage{1, 2, 0.01, "complete"}, Paid: TierUsage{3, 4, 0.03, "complete"}}
}
func runRecord(run Run) map[string]any {
	raw, _ := json.Marshal(run)
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	rows := []any{}
	for i, r := range run.Rows {
		rows = append(rows, candidateRecord(r, i+1))
	}
	m["scan_candidates"] = rows
	m["free_comment_status"] = run.Free.Status
	m["paid_comment_status"] = run.Paid.Status
	return m
}
func TestStoreAtomicPayloadAndRead(t *testing.T) {
	f := newStoreFixture(t)
	s := NewStore(f.app)
	run := sampleRun(t)
	if err := s.Save(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	rows := f.saved["candidates"].([]any)
	r := rows[0].(map[string]any)
	for _, key := range []string{"open", "high", "low", "vwap", "volume", "avg_volume", "atr14", "sma10", "sma50", "sma200", "market_cap", "previous_close", "bar_at", "change_pct", "no_chase", "r_pct", "free_quality", "paid_comment_zh"} {
		if _, ok := r[key]; !ok {
			t.Error("missing raw column", key)
		}
	}
	if _, ok := r["changePct"]; ok {
		t.Fatal("camel case in DB")
	}
	record := f.saved["run"].(map[string]any)
	if record["free_estimated_cost"] != 0.01 || record["paid_prompt_tokens"] != float64(3) || record["coverage"].(map[string]any)["marketCapSkipped"] != float64(4960) {
		t.Fatal(record)
	}
	f.run = runRecord(run)
	got, dates, err := s.Load(context.Background(), "")
	if err != nil || got == nil || got.Rows[0].Entry != 40.37 || got.Rows[0].Paid.Text != "波动仍需观察" || got.Paid.Status != "complete" || len(dates) != 2 || got.Coverage.MarketCapSkipped != 4960 {
		t.Fatal(got, dates, err)
	}
	ok, err := s.HasRun(context.Background(), run.TradeDate, run.Phase)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	f.freeCost, f.paidCost = 2, 3
	free, paid, err := s.MonthlyCost(context.Background(), run.GeneratedAt)
	if err != nil || free != 2 || paid != 3 {
		t.Fatal(free, paid, err)
	}
	f.run = nil
	got, _, err = s.Load(context.Background(), run.TradeDate)
	if err != nil || got != nil {
		t.Fatal(got, err)
	}
	f.fail = true
	if _, _, err = s.load(context.Background(), ""); err == nil {
		t.Fatal("missing tables")
	}
	if s.Save(context.Background(), run) == nil {
		t.Fatal("write failure")
	}
	if _, _, err = s.MonthlyCost(context.Background(), run.GeneratedAt); err == nil {
		t.Fatal("budget unavailable")
	}
	f.app.Env["SUPABASE_SERVICE_ROLE_KEY"] = ""
	if s.request(context.Background(), "GET", "scan_runs", nil, nil) == nil {
		t.Fatal("missing key")
	}
}
func TestStoreMalformedRowsAndNulls(t *testing.T) {
	run := sampleRun(t)
	run.Rows[0].Free = nil
	run.Rows[0].Paid = nil
	run.Rows[0].Input.SMA200 = 0
	run.Rows[0].Input.MarketCap = nil
	r := candidateRecord(run.Rows[0], 1)
	if r["sma200"] != nil || r["market_cap"] != (*float64)(nil) || r["free_quality"] != nil {
		t.Fatal(r)
	}
	m := runRecord(run)
	raw, _ := json.Marshal(m)
	v := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &v)
	got, err := decodeRun(v)
	if err != nil || got.Rows[0].Free != nil || got.Rows[0].Paid != nil {
		t.Fatal(got, err)
	}
	for _, field := range []string{"generated_at", "scan_candidates"} {
		bad := map[string]json.RawMessage{}
		for k, x := range v {
			bad[k] = x
		}
		bad[field] = json.RawMessage(`"bad"`)
		if _, err := decodeRun(bad); err == nil {
			t.Fatal(field)
		}
	}
	for _, field := range []string{"price", "free_catalyst", "free_risk_flags", "free_comment_zh"} {
		record := runRecord(sampleRun(t))
		row := record["scan_candidates"].([]any)[0].(map[string]any)
		row[field] = map[string]any{"invalid": true}
		b, _ := json.Marshal(record)
		bad := map[string]json.RawMessage{}
		_ = json.Unmarshal(b, &bad)
		if _, err := decodeRun(bad); err == nil {
			t.Fatal(field)
		}
	}
}
