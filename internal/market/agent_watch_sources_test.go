package market

import (
	"context"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var quiverSamples = []string{"quiver_claude_standard.html", "quiver_claude_enhanced.html", "quiver_chatgpt_standard.html", "quiver_chatgpt_enhanced.html"}

func quiverRaws(t *testing.T) [][]byte {
	t.Helper()
	raws := [][]byte{}
	for _, name := range quiverSamples {
		raws = append(raws, agentSample(t, name))
	}
	return raws
}

func TestAgentWatchNewSourcesReadFixtures(t *testing.T) {
	at := time.Date(2026, 10, 28, 20, 0, 0, 0, time.UTC)
	quiver, e := parseQuiverAI(quiverRaws(t), at)
	if e != nil || len(quiver.Records) != 4 || quiver.SourceRows != 4 {
		t.Fatal(e, quiver)
	}
	for i, expected := range []float64{-3.25, 5.5, 12.75, 2.0} {
		r := quiver.Records[i]
		if r.Score == nil || *r.Score != expected || r.Text == nil || !strings.HasPrefix(*r.Text, fmt.Sprintf("Backtested return since 2024-02-0%d (page label: 1Y): ", i+1)) || r.Model != nil || r.Symbol != nil || r.Direction != nil || strings.Contains(r.Agent, "Claude") || strings.Contains(r.Agent, "ChatGPT") || r.URL != mustSource(t, "quiver-ai").FetchURLs[i] {
			t.Fatalf("%+v", r)
		}
	}
	stocktwits, e := parseStocktwits([][]byte{agentSample(t, "stocktwits.json")}, at)
	if e != nil || len(stocktwits.Records) != 30 || stocktwits.SourceRows != 30 {
		t.Fatal(e, stocktwits)
	}
	first := stocktwits.Records[0]
	if first.Agent != "Example Instruments" || *first.Symbol != "XAMP" || *first.Score != 15.25 || !strings.HasPrefix(*first.Text, "Trending rank: 1. Discussion rose ahead of the fixture report.") || first.Direction != nil || first.PnL != nil || first.URL != "https://stocktwits.com/symbol/XAMP" {
		t.Fatalf("%+v", first)
	}
	ai, e := parseAI4Trade([][]byte{agentSample(t, "ai4trade.json")}, at)
	if e != nil || len(ai.Records) != 20 || ai.SourceRows != 20 {
		t.Fatal(e, ai)
	}
	if r := ai.Records[0]; r.Agent != "Fixture account 20" || r.Score == nil || *r.Score != 14.5 || r.Model != nil || r.Text == nil || *r.Text != "Total return: 14.50%." {
		t.Fatalf("%+v", r)
	}
	for id, parsed := range map[string]agentParsed{"quiver-ai": quiver, "stocktwits": stocktwits, "ai4trade": ai} {
		ids := map[string]bool{}
		for _, r := range parsed.Records {
			if r.Source != id || r.Agent == "" || r.URL == "" || r.Text == nil || r.ObservedAt != iso(at) || len(r.ID) != 24 || ids[r.ID] {
				t.Fatalf("%+v", r)
			}
			ids[r.ID] = true
		}
		later := finishAgentRecords(id, parsed.Records, at.Add(time.Hour))
		if later[0].ID != parsed.Records[0].ID {
			t.Fatal("observation time changed record ID", id)
		}
	}
}

func TestAgentWatchNewSourceSchemaChanges(t *testing.T) {
	at := time.Now()
	for _, id := range []string{"quiver-ai", "stocktwits", "ai4trade"} {
		for _, raws := range [][][]byte{nil, {[]byte(`{}`)}, {[]byte(`null`)}, {[]byte(`<html>Login required</html>`)}} {
			if _, e := mustSource(t, id).Parse(raws, at); e != errAgentSchema {
				t.Fatal(id, e)
			}
		}
	}
	for _, replacement := range []string{"-3.25", "NaN%", "Infinity%", "unknown%"} {
		raws := quiverRaws(t)
		raws[0] = []byte(strings.ReplaceAll(string(raws[0]), "-3.25%", replacement))
		if _, e := parseQuiverAI(raws, at); e != errAgentSchema {
			t.Fatal(replacement, e)
		}
	}
	for _, key := range []string{"Return (1Y)", "description-metrics", "<h1>", "Backtest Start Date", "2024-02-01"} {
		raws := quiverRaws(t)
		raws[0] = []byte(strings.ReplaceAll(string(raws[0]), key, "removed"))
		if _, e := parseQuiverAI(raws, at); e != errAgentSchema {
			t.Fatal(key, e)
		}
	}
	raw := strings.Replace(string(agentSample(t, "ai4trade.json")), `"total_profit_percent"`, `"removed"`, 1)
	if _, e := parseAI4Trade([][]byte{[]byte(raw)}, at); e != errAgentSchema {
		t.Fatal(e)
	}
	for id, raw := range map[string]string{"stocktwits": `{"symbols":[]}`, "ai4trade": `{"top_agents":[]}`} {
		if parsed, e := mustSource(t, id).Parse([][]byte{[]byte(raw)}, at); e != nil || len(parsed.Records) != 0 || parsed.SourceRows != 0 {
			t.Fatal(id, e, parsed)
		}
	}
}

func TestAgentWatchNewSourcesRefreshAndRenderContract(t *testing.T) {
	var calls atomic.Int32
	var seen sync.Map
	s, mux := testService(t, agentTransport(t, &calls, &seen))
	s.app.Env["OWNER_EMAIL"] = "owner@example.invalid"
	owner := core.User{ID: "owner", Email: "owner@example.invalid"}
	for id, count := range map[string]int{"quiver-ai": 4, "stocktwits": 10, "ai4trade": 20} {
		status, body := agentPost(t, mux, "/api/agent-watch?source="+id+"&refresh=1", owner)
		if status != 200 || body["enabled"] != true || body["code"] != "" || n(body["count"]) != float64(count) || len(arr(body["records"])) != count {
			t.Fatal(id, status, body)
		}
		if body["rankings"] != nil {
			t.Fatal(body)
		}
	}
	if calls.Load() != 6 {
		t.Fatal(calls.Load())
	}
	_, index := request(t, mux, "/api/agent-watch")
	for _, card := range arr(index["sources"]) {
		c := obj(card)
		if id := str(c["source"]); id == "quiver-ai" || id == "stocktwits" || id == "ai4trade" {
			if len(arr(c["top"])) != 3 || c["observedAt"] == nil || c["snapshotId"] == nil {
				t.Fatal(c)
			}
		}
	}
}

func TestStocktwitsSkipsBadRowsAndKeepsRankOrder(t *testing.T) {
	raw := []byte(`{"symbols":[
		{"symbol":"SECOND","rank":2,"trending_score":100},
		{"symbol":"invalid/ticker","rank":1,"trending_score":300},
		{"symbol":"BAD","rank":"third","trending_score":200},
		{"symbol":"MISSING","rank":3},null,"bad row",
		{"symbol":"FIRST","rank":1,"trending_score":1}
	]}`)
	parsed, e := parseStocktwits([][]byte{raw}, time.Now())
	if e != nil || parsed.SourceRows != 7 || len(parsed.Records) != 2 {
		t.Fatal(e, parsed)
	}
	for i, symbol := range []string{"FIRST", "SECOND"} {
		if r := parsed.Records[i]; *r.Symbol != symbol || !strings.HasPrefix(*r.Text, fmt.Sprintf("Trending rank: %d.", i+1)) {
			t.Fatalf("%+v", r)
		}
	}
}

func TestAgentWatchHidesLegacyCachedRankings(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("cached read must not fetch")
		return nil, nil
	})
	for _, src := range agentSources {
		saved := M{"at": s.now().UnixMilli(), "records": []AgentRecord{{Agent: "public account"}}, "rankings": []M{{"agent": "public account", "returnPct": 500.0}}}
		if e := s.store().Set(context.Background(), agentDataKey(src.ID), saved, retention); e != nil {
			t.Fatal(e)
		}
		_, body := request(t, mux, "/api/agent-watch?source="+src.ID)
		if body["rankings"] != nil || len(arr(body["records"])) != 1 {
			t.Fatal(src.ID, body)
		}
	}
}

func TestQuiverAgentAndDisclosureShareHostCooldown(t *testing.T) {
	for _, status := range []int{403, 429} {
		for _, first := range []string{"agent", "disclosure"} {
			t.Run(fmt.Sprintf("%d/%s", status, first), func(t *testing.T) {
				var calls atomic.Int32
				s, _ := testService(t, func(*http.Request) (*http.Response, error) {
					calls.Add(1)
					response := htmlResponse("blocked", status)
					response.Header.Set("Retry-After", "7200")
					return response, nil
				})
				code := "SOURCE_ACCESS_REQUIRED"
				minimum := 6 * time.Hour
				if status == 429 {
					code, minimum = "SOURCE_RATE_LIMITED", 2*time.Hour
				}
				ctx := context.Background()
				src := mustSource(t, "quiver-ai")
				if first == "agent" {
					if load := s.fetchAgentWatch(ctx, src); load.code != code {
						t.Fatal(load)
					}
				} else if load := s.fetchDisclosure(ctx, "congress"); load.code != code {
					t.Fatal(load)
				}
				// A separate service must see the same persisted cooldown in either direction.
				other := New(s.app)
				if load := other.fetchAgentWatch(ctx, src); load.code != code || load.state.NextAttemptAt < s.now().Add(minimum-time.Second).UnixMilli() {
					t.Fatal(load)
				}
				if load := other.fetchDisclosure(ctx, "insiders"); load.code != code || n(load.state["nextAttemptAt"]) < float64(s.now().Add(minimum-time.Second).UnixMilli()) {
					t.Fatal(load)
				}
				if calls.Load() != 1 {
					t.Fatal("host cooldown allowed another request", calls.Load())
				}
			})
		}
	}
}
