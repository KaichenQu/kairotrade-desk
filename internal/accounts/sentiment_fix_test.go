package accounts

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestSentimentEnumerationPrivacy(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), func(map[string]any) *http.Response {
		return modelReply(`[{"symbol":"SECRET","bias":"neutral","themes":[]}]`)
	})
	if w := machine("POST", "/api/sentiment/ingest", sentimentToken, batchOf("SECRET")); w.Code != 202 {
		t.Fatal(w.Code)
	}
	idle(t)
	for _, user := range []string{"", "alice"} {
		before := sentimentSvc.app.Cache.Status()
		w := invoke(mux, "GET", "/api/sentiment", nil, "", user, "")
		after := sentimentSvc.app.Cache.Status()
		if w.Body.String() != "{\"items\":[]}\n" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(user, w.Body.String(), w.Header())
		}
		if before["hits"] != after["hits"] || before["misses"] != after["misses"] {
			t.Fatal("enumeration read the cache", user)
		}
	}
	if w := invoke(mux, "GET", "/api/sentiment", nil, "", "owner", ""); !strings.Contains(w.Body.String(), "SECRET") {
		t.Fatal(w.Body.String())
	}
}

func TestSentimentPrivateFallbackNeverReachesOtherReaders(t *testing.T) {
	_, mux := sentimentFixture(t, sentimentEnv(), nil)
	old := sentimentDigest{Items: []sentimentItem{{Symbol: "SECRET", Summary: "private digest", Themes: []string{}, Posts: []sentimentPost{}}}}
	key, _ := sentimentSvc.sentimentKey()
	for _, storage := range []string{key, legacySentimentKey} {
		sentimentSvc.app.Cache.Set(t.Context(), storage, old, time.Hour)
		for _, user := range []string{"", "alice"} {
			w := invoke(mux, "GET", "/api/sentiment?symbols=SECRET", nil, "", user, "")
			if w.Body.String() != "{\"items\":[]}\n" {
				t.Fatal(user, storage, w.Body.String())
			}
		}
		if w := invoke(mux, "GET", "/api/sentiment?symbols=SECRET", nil, "", "owner", ""); !strings.Contains(w.Body.String(), "private digest") {
			t.Fatal(storage, w.Body.String())
		}
		sentimentSvc.app.Cache.Delete(t.Context(), storage)
	}
}

func TestSentimentReadBoundsAndCacheHeaders(t *testing.T) {
	_, mux := sentimentFixture(t, sentimentEnv(), nil)
	sharedSentiment(t, sentimentSvc, "NVDA", time.Hour)
	for _, cookie := range []string{"", "session=fixture"} {
		w := invoke(mux, "GET", "/api/sentiment?symbols=NVDA", nil, cookie, "", "")
		want := "public, max-age=300"
		if cookie != "" {
			want = "no-store"
		}
		vary := strings.Join(w.Header().Values("Vary"), ",")
		if w.Header().Get("Cache-Control") != want || !strings.Contains(vary, "Authorization") || !strings.Contains(vary, "Cookie") {
			t.Fatal(w.Header())
		}
	}
	if w := invoke(mux, "GET", "/api/sentiment?symbols=NONE", nil, "", "", ""); w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	symbols := []string{}
	for i := range 129 {
		symbols = append(symbols, fmt.Sprintf("S%d", i))
	}
	for _, method := range []string{"GET", "HEAD"} {
		for _, user := range []string{"", "alice"} {
			for n, want := range map[int]int{10: 200, 11: 400} {
				w := invoke(mux, method, "/api/sentiment?symbols="+strings.Join(symbols[:n], ","), nil, "", user, "")
				if w.Code != want {
					t.Fatal(method, user, n, w.Code)
				}
			}
		}
	}
	for n, want := range map[int]int{128: 200, 129: 400} {
		if w := invoke(mux, "HEAD", "/api/sentiment?symbols="+strings.Join(symbols[:n], ","), nil, "", "owner", ""); w.Code != want {
			t.Fatal(n, w.Code)
		}
	}
	raw := strings.Repeat(" ", 128*48+1)
	r := httptest.NewRequest("GET", "/api/sentiment?symbols="+url.QueryEscape(raw), nil)
	if _, err := sentimentSymbols(r); err == nil {
		t.Fatal("raw length unbounded")
	}
}

var demandNames = strings.Fields("MRNA SOXL SOXS TQQQ SQQQ TSLL NVDL AMC NVCR RIVN GLD SLV IBIT SPCX DJT NOK NU AAL GRAB RKT ADT KVUE SNAP CMCSA")

func TestSentimentQueueBudgetAndFastPaths(t *testing.T) {
	_, mux := sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	// Avoid cold base selection in a request-cost test.
	s.app.Cache.SetShared(t.Context(), core.PublicKey("sentiment", "base"), []string{"NVDA"}, time.Minute)
	view := func(user string, names ...string) {
		invoke(mux, "GET", "/api/sentiment?symbols="+strings.Join(names, ","), nil, "", user, "")
	}
	view("alice", demandNames[:10]...)
	pending := map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 1 {
		t.Fatal("one request consumed multiple slots", pending)
	}
	for _, name := range demandNames[1:12] {
		view("alice", name)
	}
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 10 {
		t.Fatal("daily budget", pending)
	}
	key, _ := core.PrivateKey("alice", "sentiment", "enqueue:"+s.now().UTC().Format("2006-01-02"))
	var used int
	s.app.Cache.Get(t.Context(), key, &used)
	if used != 10 || strings.Contains(key, "alice") {
		t.Fatal("private quota", key, used)
	}
	for _, name := range demandNames[10:20] {
		view("bob", name)
	}
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 20 {
		t.Fatal("shared cap", pending)
	}
	lock := core.PublicKey("sentiment", "mutation")
	token, ok, err := s.app.Cache.Acquire(t.Context(), lock, time.Minute)
	if err != nil || !ok {
		t.Fatal(err)
	}
	defer s.app.Cache.Release(t.Context(), lock, token)
	start := time.Now()
	view("charlie", demandNames[0])
	view("charlie", demandNames[20])
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("repeat/full queue took mutation lock")
	}
	s.app.Cache.Release(t.Context(), lock, token)
	s.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	s.app.Cache.SetShared(t.Context(), sentimentDemandKey, map[string]time.Time{}, 7*24*time.Hour)
	view("alice", demandNames[10])
	nextKey, _ := core.PrivateKey("alice", "sentiment", "enqueue:"+s.now().UTC().Format("2006-01-02"))
	used = 0
	s.app.Cache.Get(t.Context(), nextKey, &used)
	if used != 1 {
		t.Fatal("daily quota did not reset", used)
	}

}

func TestSentimentQueueEligibilityAndEmptyCooldown(t *testing.T) {
	machine, mux := sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	t.Cleanup(func() { s.app.Cache.Close() })
	now := time.Now()
	s.now = func() time.Time { return now }
	s.app.Cache.SetShared(t.Context(), core.PublicKey("sentiment", "base"), []string{"NVDA"}, time.Hour)
	view := func(symbol string) { invoke(mux, "GET", "/api/sentiment?symbols="+symbol, nil, "", "alice", "") }
	view("NVDA")
	view("ZZUNKNOWN")
	pending := map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 0 {
		t.Fatal("base/unknown queued", pending)
	}
	// A valid daily series makes a ticker outside the known universe eligible.
	s.app.Cache.SetShared(t.Context(), "ohlcv:v1:US:STORED:1d", map[string]any{"t": []int64{now.Unix()}, "c": []float64{10}, "v": []float64{100}}, time.Hour)
	view("STORED")
	view("MRNA")
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if len(pending) != 2 {
		t.Fatal("known/stored eligibility", pending)
	}
	sharedSentiment(t, s, "MRNA", sentimentTTL)
	redis.FastForward(sentimentTTL + time.Second)
	now = now.Add(sentimentTTL + time.Second)
	view("MRNA")
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if _, exists := pending["MRNA"]; exists {
		t.Fatal("empty scan requeued before 7 days")
	}
	// Pending scan validation must reject invalid keys even when already in Redis.
	pending["bad/id"] = now
	s.app.Cache.SetShared(t.Context(), sentimentDemandKey, pending, 7*24*time.Hour)
	w := machine("GET", "/api/sentiment/targets?scope=base", sentimentToken, "")
	var out struct {
		Symbols []string `json:"symbols"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || slices.Contains(out.Symbols, "bad/id") {
		t.Fatal(w.Code, w.Body.String())
	}
	redis.FastForward(4 * 24 * time.Hour)
	now = now.Add(4 * 24 * time.Hour)
	view("MRNA")
	pending = map[string]time.Time{}
	s.app.Cache.Get(t.Context(), sentimentDemandKey, &pending)
	if pending["MRNA"].IsZero() {
		t.Fatal("expired cooldown did not release ticker", pending)
	}
}

func TestSentimentAnonymousReadCostAndOutage(t *testing.T) {
	machine, _ := sentimentFixture(t, sentimentEnv(), nil)
	s := sentimentSvc
	before := s.app.Cache.Status()
	w := machine("GET", "/api/sentiment?symbols=A,B,C,D,E,F,G,H,I,J", "", "")
	after := s.app.Cache.Status()
	reads := after["hits"].(uint64) + after["misses"].(uint64) - before["hits"].(uint64) - before["misses"].(uint64)
	if w.Code != 200 || reads != 10 {
		t.Fatal("targeted snapshot read cost", w.Code, reads)
	}
	redis := miniredis.RunT(t)
	s.app.Cache = core.NewCache("redis://" + redis.Addr())
	redis.Close()
	t.Cleanup(func() { s.app.Cache.Close() })
	w = machine("GET", "/api/sentiment?symbols=NVDA", "", "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("outage blank was cached", w.Code, w.Header())
	}
}

func TestSentimentOwnerEmailDoesNotOverrideOwnerID(t *testing.T) {
	env := sentimentEnv()
	env["OWNER_EMAIL"] = "owner@example.com"
	_, mux := sentimentFixture(t, env, nil)
	sharedSentiment(t, sentimentSvc, "SECRET", time.Hour)
	key, _ := sentimentSvc.sentimentKey()
	sentimentSvc.app.Cache.Set(t.Context(), key, sentimentDigest{Items: []sentimentItem{{Symbol: "PRIVATE", Summary: "private digest", Themes: []string{}, Posts: []sentimentPost{}}}}, time.Hour)
	for _, path := range []string{"/api/sentiment", "/api/sentiment?symbols=PRIVATE"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host, r.RemoteAddr = "127.0.0.1:3000", "127.0.0.1:50000"
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "b", Email: "owner@example.com"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Body.String() != "{\"items\":[]}\n" {
			t.Error(path, w.Code, w.Body.String())
		}
	}
}
