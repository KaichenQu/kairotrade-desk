package accounts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func sharedSentiment(t *testing.T, s *Service, symbol string, ttl time.Duration) {
	t.Helper()
	item := sentimentDigest{GeneratedAt: "2026-10-28T08:00:00Z", Items: []sentimentItem{{Symbol: symbol, Bias: "bullish", Summary: "stored", Themes: []string{}, Posts: []sentimentPost{}}}}
	if err := s.storeSentiment(t.Context(), item, ttl); err != nil {
		t.Fatal(err)
	}
}

func TestSentimentSharedReadAndDemand(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	sharedSentiment(t, s, "NVDA", time.Hour)
	w := machine("GET", "/api/sentiment?symbols=NVDA", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "stored") || w.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	for range 2 {
		invoke(mux, "GET", "/api/sentiment?symbols=MRNA", nil, "", "alice", "")
	}
	var pending map[string]time.Time
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 1 || pending["MRNA"].IsZero() {
		t.Fatal(pending)
	}
	first := pending["MRNA"]
	invoke(mux, "GET", "/api/sentiment?symbols=OTHER", nil, "", "", "")
	invoke(mux, "HEAD", "/api/sentiment?symbols=SOXL", nil, "", "alice", "")
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 1 || !pending["MRNA"].Equal(first) {
		t.Fatal(pending)
	}
	if w := invoke(mux, "GET", "/api/sentiment?symbols=bad%2Fid", nil, "", "alice", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	targets := machine("GET", "/api/sentiment/targets?scope=base", sentimentToken, "")
	var out struct {
		Symbols []string `json:"symbols"`
	}
	json.Unmarshal(targets.Body.Bytes(), &out)
	if targets.Code != 200 || len(out.Symbols) != 29 || !slices.Contains(out.Symbols, "MRNA") {
		t.Fatal(targets.Code, out)
	}
	s.now = func() time.Time { return time.Now().Add(7*24*time.Hour + time.Second) }
	targets = machine("GET", "/api/sentiment/targets?scope=base", sentimentToken, "")
	json.Unmarshal(targets.Body.Bytes(), &out)
	if len(out.Symbols) != 28 {
		t.Fatal("expired demand", out)
	}
}

func TestSentimentSharedMergePartialFailureAndTTL(t *testing.T) {
	var mu sync.Mutex
	sizes := []int{}
	machine, mux := sentimentFixture(t, sentimentEnv(), echo(t, &sizes, &mu))
	redis := miniredis.RunT(t)
	sentimentSvc.app.Cache = core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { sentimentSvc.app.Cache.Close() })
	sharedSentiment(t, sentimentSvc, "BAD", time.Hour)
	sharedSentiment(t, sentimentSvc, "KEEP", 2*time.Hour)
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf("S0", "S1", "S2", "S3", "S4", "S5", "BAD")); w.Code != 202 {
		t.Fatal(w.Code)
	}
	idle(t)
	body := invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "").Body.String()
	if !strings.Contains(body, "S0") || !strings.Contains(body, "BAD") || !strings.Contains(body, "KEEP") {
		t.Fatal(body)
	}
	redis.FastForward(time.Hour + time.Second)
	body = invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "").Body.String()
	if strings.Contains(body, `"BAD"`) || !strings.Contains(body, "KEEP") || !strings.Contains(body, "S0") {
		t.Fatal(body)
	}
	redis.FastForward(2 * time.Hour)
	body = invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "").Body.String()
	if strings.Contains(body, "KEEP") || !strings.Contains(body, "S0") {
		t.Fatal(body)
	}
	redis.FastForward(70 * time.Hour)
	body = invoke(mux, "GET", "/api/sentiment", nil, "", "owner", "").Body.String()
	if body != "{\"items\":[]}\n" {
		t.Fatal(body)
	}
}

func TestSentimentScopesAndBound(t *testing.T) {
	env := sentimentEnv()
	delete(env, "OWNER_USER_ID")
	machine, _ := sentimentFixture(t, env, nil)
	for _, token := range []string{"", "wrong"} {
		if w := machine("GET", "/api/sentiment/targets?scope=base", token, ""); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	if w := machine("GET", "/api/sentiment/targets?scope=base", sentimentToken, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := machine("GET", "/api/sentiment/targets?scope=invalid", sentimentToken, ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for i := range sentimentMaxEntries + 2 {
		sharedSentiment(t, sentimentSvc, fmt.Sprintf("B%d", i), time.Hour)
	}
	var index map[string]string
	sentimentSvc.app.Cache.Get(t.Context(), sentimentIndexKey, &index)
	if len(index) != sentimentMaxEntries {
		t.Fatal(len(index))
	}
	if hit, _ := sentimentSvc.app.Cache.Get(t.Context(), sentimentItemKey("B0"), nil); hit {
		t.Fatal("evicted item key remains")
	}
	if _, ok := index["B0"]; ok {
		t.Fatal("oldest entry retained")
	}
	if strings.Contains(sentimentIndexKey, "owner") || strings.Contains(sentimentDemandKey, "owner") || !strings.HasPrefix(sentimentItemKey("NVDA"), "public:") {
		t.Fatal("private identity in public key")
	}
}

func TestSentimentDemandAcrossServicesAndIngestRemoval(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), func(map[string]any) *http.Response {
		return modelReply(`[{"symbol":"MRNA","bias":"neutral","themes":[]}]`)
	})
	s := sentimentSvc
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	other := New(&core.App{Env: s.app.Env, Cache: core.NewCache("redis://" + redis.Addr())})
	t.Cleanup(func() { s.app.Cache.Close(); other.app.Cache.Close() })
	invoke(mux, "GET", "/api/sentiment?symbols=MRNA", nil, "", "alice", "")
	if _, err := other.sentimentDemand(core.WithUser(t.Context(), core.User{ID: "bob"}), []string{"MRNA"}, true); err != nil {
		t.Fatal(err)
	}
	var pending map[string]time.Time
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 1 {
		t.Fatal(pending)
	}
	redis.FastForward(7*24*time.Hour + time.Second)
	pending = map[string]time.Time{}
	if hit, _ := s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending); hit {
		t.Fatal("queue Redis TTL", pending)
	}
	invoke(mux, "GET", "/api/sentiment?symbols=MRNA", nil, "", "alice", "")
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf("MRNA")); w.Code != 202 {
		t.Fatal(w.Code)
	}
	idle(t)
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 0 {
		t.Fatal("successful ingest did not drain demand", pending)
	}
	w := invoke(mux, "GET", "/api/sentiment?symbols=MRNA", nil, "", "alice", "")
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	if w := machine("GET", "/api/sentiment?symbols=MRNA", "bad-session", ""); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestSentimentStorageBytes(t *testing.T) {
	_, _ = sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { s.app.Cache.Close() })
	count := int64(9223372036854775807)
	item := sentimentItem{Bias: "bullish", Themes: []string{}, Posts: []sentimentPost{}}
	for range 4 {
		item.Points = append(item.Points, sentimentPoint{Tone: "bullish", Text: strings.Repeat("界", 42)})
	}
	for range 5 {
		item.Themes = append(item.Themes, strings.Repeat("界", 24))
	}
	for range 10 {
		item.Posts = append(item.Posts, sentimentPost{URL: "https://example.com/" + strings.Repeat("a", 280), Author: strings.Repeat("界", 40), Text: strings.Repeat("界", 280), Zh: strings.Repeat("界", 400), At: "2026-10-28T08:00:00Z", Gist: strings.Repeat("界", 60), Tone: "bullish", Likes: &count, Reposts: &count, Views: &count})
	}
	for i := range 78 {
		item.Symbol = fmt.Sprintf("SYMBOL%018d", i)
		digest := sentimentDigest{GeneratedAt: "2026-10-28T08:00:00Z", Items: []sentimentItem{item}}
		raw, _ := json.Marshal(digest)
		if len(raw) > sentimentItemBytes {
			t.Fatal("valid maximal item rejected", len(raw))
		}
		if err := s.storeSentiment(t.Context(), digest, sentimentTTL); err != nil {
			t.Fatal(err)
		}
		if i == 57 || i == 77 {
			bytes := 0
			for _, key := range redis.Keys() {
				value, _ := redis.Get(key)
				bytes += len(key) + len(value)
			}
			t.Logf("symbols=%d (base=28 demand=20 owner=%d) item_json_bytes=%d redis_key_value_bytes=%d", i+1, i+1-48, len(raw), bytes)
		}
	}
}

func TestSentimentCanonicalSymbols(t *testing.T) {
	var batch sentimentBatch
	if err := json.Unmarshal([]byte(batchOf("NYMEX:CL1!", "ES=F", "NASDAQ:NVDA")), &batch); err != nil {
		t.Fatal(err)
	}
	if err := batch.validate(); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"CL", "ES", "NVDA"} {
		if batch.Items[i].Symbol != want {
			t.Fatal(batch.Items)
		}
	}
	for _, raw := range []string{"NYMEX:CL1!", "CL=F", "CL", "cl1!"} {
		r := httptest.NewRequest("GET", "/api/sentiment?symbols="+url.QueryEscape(raw), nil)
		got, err := sentimentSymbols(r)
		if err != nil || !slices.Equal(got, []string{"CL"}) {
			t.Fatal(raw, got, err)
		}
	}
	for _, symbol := range []string{"SSE:600000", "SZSE:600000"} {
		if sentimentSymbol(symbol) != symbol {
			t.Fatal("exchange identity lost", symbol)
		}
	}
	for _, raw := range []string{"bad/id", "owner@example.com", "!", "<script>"} {
		batch.Items[0].Symbol = raw
		if err := batch.validate(); err == nil {
			t.Fatal("invalid ingest symbol", raw)
		}
	}
}

func TestSentimentReplaceAndFilter(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	sharedSentiment(t, s, "NVDA", time.Hour)
	sharedSentiment(t, s, "AMD", time.Hour)
	w := machine("GET", "/api/sentiment?symbols=NVDA", "", "")
	if strings.Contains(w.Body.String(), "AMD") {
		t.Fatal("unrequested symbol", w.Body.String())
	}
	next := sentimentDigest{GeneratedAt: "2026-10-29T08:00:00Z", Items: []sentimentItem{{Symbol: "NVDA", Bias: "bearish", Summary: "replacement", Themes: []string{}, Posts: []sentimentPost{}}}}
	if err := s.storeSentiment(t.Context(), next, sentimentTTL); err != nil {
		t.Fatal(err)
	}
	w = invoke(mux, "GET", "/api/sentiment?symbols=NVDA,AMD", nil, "", "", "")
	if strings.Count(w.Body.String(), `"symbol":"NVDA"`) != 1 || !strings.Contains(w.Body.String(), "replacement") || !strings.Contains(w.Body.String(), `"symbol":"AMD"`) {
		t.Fatal(w.Body.String())
	}
	for _, path := range []string{"/api/sentiment/targets", "/api/sentiment/targets?scope=owner"} {
		if w := machine("GET", path, sentimentToken, ""); w.Code != 200 || w.Body.String() != `{"symbols":["CL1!","ES1!"]}`+"\n" {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
}

func TestSentimentSuccessfulChunkSurvivesSiblingDeadline(t *testing.T) {
	var mu sync.Mutex
	sizes := []int{}
	_, _ = sentimentFixture(t, sentimentEnv(), echo(t, &sizes, &mu))
	s := sentimentSvc
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { s.app.Cache.Close() })
	transport := s.app.Client.Transport
	s.app.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(raw), "BAD") {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		return transport.RoundTrip(r)
	})
	var batch sentimentBatch
	if err := json.Unmarshal([]byte(batchOf("S0", "S1", "S2", "S3", "S4", "S5", "BAD")), &batch); err != nil {
		t.Fatal(err)
	}
	if err := batch.validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	s.ingestAnalysis(ctx, batch)
	if hit, err := s.app.Cache.Get(t.Context(), sentimentItemKey("S0"), nil); err != nil || !hit {
		t.Fatal("successful chunk lost at sibling timeout", hit, err)
	}
}

func TestSentimentContinuousContractAliases(t *testing.T) {
	for raw, want := range map[string]string{"NQ2!": "NQ", "CME_MINI:NQ2!": "NQ", "M2K2!": "M2K", "CL!": "CL", "CME:ZZ2!": "CME:ZZ2!"} {
		r := httptest.NewRequest("GET", "/api/sentiment?symbols="+url.QueryEscape(raw), nil)
		got, err := sentimentSymbols(r)
		if err != nil || !slices.Equal(got, []string{want}) {
			t.Fatal(raw, got, err)
		}
	}
}

func TestSentimentFutureRootsSync(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/lib/futuresContracts.ts")
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{}
	for _, match := range regexp.MustCompile(`(?m)^  ([A-Z0-9]+): \{ root: '`).FindAllStringSubmatch(string(raw), -1) {
		roots = append(roots, match[1])
	}
	if !slices.Equal(roots, sentimentFutureRoots) {
		t.Fatal("future roots drift", roots, sentimentFutureRoots)
	}
}
