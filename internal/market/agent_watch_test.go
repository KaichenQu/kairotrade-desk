package market

import (
	"context"
	"encoding/json"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func agentSample(t *testing.T, name string) []byte {
	t.Helper()
	b, e := os.ReadFile("testdata/agentwatch/" + name)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// agentTransport serves the synthetic samples by upstream URL and records every request.
func agentTransport(t *testing.T, calls *atomic.Int32, seen *sync.Map) roundTripper {
	return func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		seen.Store(r.URL.String(), r.Header.Clone())
		name := ""
		switch {
		case strings.Contains(r.URL.RawQuery, "KXFEDDECISION"):
			name = "kalshi_fed.json"
		case strings.Contains(r.URL.RawQuery, "KXCPI"):
			name = "kalshi_cpi.json"
		case r.URL.Host == "gamma-api.polymarket.com":
			name = "polymarket_fed.json"
		case r.URL.Host == "api.stocktwits.com":
			name = "stocktwits.json"
		case r.URL.Host == "ai4trade.ai":
			name = "ai4trade.json"
		case r.URL.Host == "www.quiverquant.com":
			src := mustSource(t, "quiver-ai")
			for i, target := range src.FetchURLs {
				if r.URL.String() == target {
					name = quiverSamples[i]
				}
			}
		default:
			t.Errorf("unexpected upstream %s", r.URL)
			return htmlResponse("", 404), nil
		}
		contentType := "application/json"
		if strings.HasSuffix(name, ".html") {
			contentType = "text/html"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(string(agentSample(t, name))))}, nil
	}
}

func agentPost(t *testing.T, mux http.Handler, target string, user core.User) (int, M) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, target, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), user)))
	var v M
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Body.String(), e)
	}
	return w.Code, v
}

func mustSource(t *testing.T, id string) agentSource {
	src, ok := agentSourceByID(id)
	if !ok {
		t.Fatal(id)
	}
	return src
}

func TestAgentWatchParsersReadFixtures(t *testing.T) {
	at := time.Date(2026, 10, 23, 12, 0, 4, 0, time.UTC)
	fed, e := mustSource(t, "kalshi-fed").Parse([][]byte{agentSample(t, "kalshi_fed.json")}, at)
	if e != nil || len(fed.Records) != 15 || fed.SourceRows != 15 {
		t.Fatal(e, len(fed.Records), fed.SourceRows)
	}
	hold := fed.Records[2]
	if hold.Agent != "Policy unchanged" || *hold.Symbol != "KXFEDDECISION-26OCT" || *hold.Score != 0.75 || *hold.Since != "2026-10-28T18:00:00Z" || hold.URL == "" || hold.ObservedAt != "2026-10-23T12:00:04.000Z" || len(hold.ID) != 24 || hold.Source != "kalshi-fed" {
		t.Fatalf("%+v", hold)
	}
	cpi, e := mustSource(t, "kalshi-cpi").Parse([][]byte{agentSample(t, "kalshi_cpi.json")}, at)
	if e != nil || len(cpi.Records) != 12 || *cpi.Records[2].Symbol != "KXCPI-26OCT" || cpi.Records[2].Agent != "Above 0.1%" || *cpi.Records[2].Score != 0.89 {
		t.Fatalf("%v %+v", e, cpi.Records)
	}
	pm, e := mustSource(t, "polymarket-fed").Parse([][]byte{agentSample(t, "polymarket_fed.json")}, at)
	if e != nil || len(pm.Records) != 4 || pm.SourceRows != 7 {
		t.Fatal(e, len(pm.Records))
	}
	first := pm.Records[0]
	if first.Agent != "Current band" || *first.Score != 0.81 || first.URL != "https://polymarket.com/event/fixture-policy-band" || *first.Text != "Will the policy target stay in its current band?" {
		t.Fatalf("%+v", first)
	}
	ids := map[string]bool{}
	perEvent := map[string]int{}
	for _, r := range pm.Records {
		ids[r.ID] = true
		perEvent[*r.Symbol]++
		if r.Agent == "" || r.URL == "" || perEvent[*r.Symbol] > 8 {
			t.Fatalf("%+v", r)
		}
	}
	if len(ids) != len(pm.Records) || perEvent["fixture-unscheduled-decision"] != 1 {
		t.Fatal(ids, perEvent)
	}
	long := finishAgentRecords("x", []AgentRecord{{Agent: "a", Text: ptr(strings.Repeat("理", 700))}}, at)
	if len([]rune(*long[0].Text)) != 600 {
		t.Fatal(len([]rune(*long[0].Text)))
	}
}

func TestAgentWatchSchemaChange(t *testing.T) {
	at := time.Now()
	legacy := strings.ReplaceAll(string(agentSample(t, "kalshi_fed.json")), `"last_price_dollars"`, `"last_price_cents"`)
	pmMissing := strings.Replace(string(agentSample(t, "polymarket_fed.json")), `"outcomePrices"`, `"prices"`, 1)
	cases := map[string][][]byte{
		"kalshi-fed":     {[]byte(legacy)},
		"kalshi-cpi":     {[]byte(`{"cursor":""}`)},
		"polymarket-fed": {[]byte(pmMissing)},
	}
	for id, raws := range cases {
		if _, e := mustSource(t, id).Parse(raws, at); e == nil || e.Error() != "SOURCE_SCHEMA_CHANGED" {
			t.Fatal(id, e)
		}
	}
	s, mux := testService(t, func(*http.Request) (*http.Response, error) { return jsonResponse(M{"cursor": ""}), nil })
	s.app.Env["OWNER_EMAIL"] = "owner@example.invalid"
	_, body := agentPost(t, mux, "/api/agent-watch?source=kalshi-fed&refresh=1", core.User{ID: "owner", Email: "owner@example.invalid"})
	if body["code"] != "SOURCE_SCHEMA_CHANGED" || body["message"] != disclosureMessages["SOURCE_SCHEMA_CHANGED"].Text(core.English) {
		t.Fatal(body)
	}
}

func TestAgentWatchDisabledSourceDoesNotFetch(t *testing.T) {
	var calls atomic.Int32
	var seen sync.Map
	s, _ := testService(t, agentTransport(t, &calls, &seen))
	src := mustSource(t, "quiver-ai")
	src.Enabled = func(*Service) bool { return false }
	load := s.fetchAgentWatch(context.Background(), src)
	body := s.agentDetail(src, load, "", core.English)
	if body["enabled"] != false || body["code"] != "SOURCE_DISABLED" || body["message"] != agentMessages["SOURCE_DISABLED"].Text(core.English) || calls.Load() != 0 {
		t.Fatal(body, calls.Load())
	}
}

func TestAgentWatchScheduleOncePerSlotAcrossInstancesAndRestarts(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	var seen sync.Map
	transport := agentTransport(t, &calls, &seen)
	s := officialFixture(t, redis, transport)
	other := officialFixture(t, redis, transport)
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	s.now, other.now = func() time.Time { return now }, func() time.Time { return now }
	ctx := context.Background()
	mux := http.NewServeMux()
	s.Register(mux)
	for window := 0; window < 3; window++ {
		for minute := 0; minute < 3; minute++ {
			s.refreshScheduledAgentWatch(ctx)
			other.refreshScheduledAgentWatch(ctx)
			now = now.Add(time.Minute)
			redis.FastForward(time.Minute)
		}
		expected := []int32{9, 13, 22}[window]
		if calls.Load() != expected {
			t.Fatal("unexpected scheduled calls", window, calls.Load())
		}
		_, index := request(t, mux, "/api/agent-watch")
		for _, card := range arr(index["sources"]) {
			c := obj(card)
			if c["enabled"] == true && (c["stale"] != false || c["code"] != "" || n(c["count"]) == 0 || len(arr(c["top"])) != 3) {
				t.Fatal(c)
			}
		}
		now = now.Truncate(12 * time.Hour).Add(11*time.Hour + 59*time.Minute)
		other.refreshScheduledAgentWatch(ctx)
		if calls.Load() != expected {
			t.Fatal("restart repeated current window")
		}
		now = now.Add(time.Minute)
		redis.FastForward(12 * time.Hour)
	}
}

func TestAgentWatchHandlers(t *testing.T) {
	var calls atomic.Int32
	var seen sync.Map
	s, mux := testService(t, agentTransport(t, &calls, &seen))
	if status, body := request(t, mux, "/api/agent-watch?source=alpha-arena"); status != 400 || body["error"] == nil {
		t.Fatal(status, body)
	}
	if status, _ := request(t, mux, "/api/agent-watch?source=kalshi-fed&refresh=1"); status != 403 || calls.Load() != 0 {
		t.Fatal(status)
	}
	s.app.Env["OWNER_EMAIL"] = "owner@example.invalid"
	if status, body := agentPost(t, mux, "/api/agent-watch?source=kalshi-fed&refresh=1", core.User{ID: "member", Email: "member@example.invalid"}); status != 403 || calls.Load() != 0 {
		t.Fatal(status, body)
	}
	status, index := request(t, mux, "/api/agent-watch")
	if status != 200 || len(arr(index["sources"])) != len(agentSources) || calls.Load() != 0 {
		t.Fatal(status, index)
	}
	for _, item := range arr(index["sources"]) {
		card := obj(item)
		if card["label"] != agentSourceLabels[str(card["source"])].Text(core.English) || card["label"] == "" {
			t.Fatal("Agent Watch must share the neutral inventory label", card)
		}
	}
	owner := core.User{ID: "owner", Email: "owner@example.invalid"}
	for _, id := range []string{"kalshi-fed", "polymarket-fed"} {
		if _, body := agentPost(t, mux, "/api/agent-watch?source="+id+"&refresh=1", owner); body["code"] != "" {
			t.Fatal(body)
		}
	}
	if _, body := agentPost(t, mux, "/api/agent-watch?source=kalshi-fed&refresh=1", owner); calls.Load() != 2 || body["code"] != "" {
		t.Fatal("cooldown refetched", body, calls.Load())
	}
	_, index = request(t, mux, "/api/agent-watch")
	fed := obj(arr(index["sources"])[0])
	if fed["source"] != "kalshi-fed" || n(fed["count"]) != 15 || len(arr(fed["top"])) != 3 || fed["stale"] != false || !strings.HasPrefix(str(fed["snapshotId"]), "kalshi-fed:") || fed["observedAt"] == nil {
		t.Fatal(fed)
	}
	_, detail := request(t, mux, "/api/agent-watch?source=kalshi-fed&symbol=kxfeddecision-26dec")
	if n(detail["count"]) != 5 || len(arr(detail["records"])) != 5 || detail["nextRefreshAt"] == nil || obj(arr(detail["records"])[0])["symbol"] != "KXFEDDECISION-26DEC" {
		t.Fatal(detail)
	}
	_, detail = request(t, mux, "/api/agent-watch?source=polymarket-fed")
	if len(arr(detail["records"])) > 50 || n(detail["count"]) == 0 {
		t.Fatal(detail)
	}
	s.now = func() time.Time { return time.Now().Add(14 * time.Hour) }
	if _, detail = request(t, mux, "/api/agent-watch?source=kalshi-fed"); detail["stale"] != true {
		t.Fatal(detail)
	}
	if status, _ := request(t, mux, "/api/agent-watch?source=kalshi-fed&symbol=%3Cx%3E"); status != 400 {
		t.Fatal(status)
	}
}
