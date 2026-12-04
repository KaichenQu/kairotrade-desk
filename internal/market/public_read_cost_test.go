package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"kairotrade/internal/core"
)

func TestDataSourcesIsCachedForAMinute(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { return nil, nil })
	call := func() (*httptest.ResponseRecorder, int) {
		before := redis.CommandCount()
		w := httptest.NewRecorder()
		s.dataSources(w, httptest.NewRequest(http.MethodGet, "/api/data-sources", nil))
		return w, redis.CommandCount() - before
	}
	first, firstCmds := call()
	second, secondCmds := call()
	t.Log("redis commands: first", firstCmds, "second", secondCmds)
	if first.Header().Get("Cache-Control") != "public, max-age=60" || second.Body.String() != first.Body.String() {
		t.Fatal(first.Header(), first.Body.String(), second.Body.String())
	}
	// Remember's hit is one GET; the per-provider snapshot reads are gone.
	if secondCmds != 1 || firstCmds <= secondCmds {
		t.Fatal(firstCmds, secondCmds)
	}
}

func TestRegisterPublicSkipsRedisForARecentRegistration(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, nil)
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	s.registerPublic(ctx, kindQuote, []string{"AAPL"}, 50)
	before := redis.CommandCount()
	s.registerPublic(ctx, kindQuote, []string{"AAPL"}, 50)
	if got := redis.CommandCount() - before; got != 1 {
		t.Fatal("re-registration should cost one registry read", got)
	}
	_ = s.store().SetShared(ctx, publicKey("registry", kindQuote), []string{"NVDA"}, publicRegistryTTL)
	s.registerPublic(ctx, kindQuote, []string{"AAPL"}, 50)
	if got := s.publicEntries(ctx, kindQuote, nil); !slices.Contains(got, "AAPL") {
		t.Fatal("evicted id stayed out of the registry", got)
	}
	_ = s.store().SetShared(ctx, publicKey("registry", kindQuote), []string{"AAPL"}, publicRegistryTTL)
	s.registerPublic(ctx, kindQuote, []string{"MSFT"}, 50)
	if got := s.publicEntries(ctx, kindQuote, nil); len(got) != 2 {
		t.Fatal(got)
	}
	s.now = func() time.Time { return time.Date(2026, 10, 17, 14, 0, 0, 0, time.UTC) }
	before = redis.CommandCount()
	s.registerPublic(ctx, kindQuote, []string{"AAPL"}, 50)
	if redis.CommandCount() == before {
		t.Fatal("registration older than an hour was skipped")
	}
}

func TestMacroTonePromptCarriesOnlyUnjudgedSeries(t *testing.T) {
	redis := miniredis.RunT(t)
	var calls atomic.Int32
	seen := make(chan []M, 2)
	s := macroToneService(t, redis, macroToneTransport(t, &calls, seen, nil, toneAll))
	_ = s.store().SetShared(context.Background(), macroToneKey("cpi-yoy", "2026-09"), M{"tone": "bearish"}, macroToneRetention)
	s.syncPublicItem(context.Background(), publicSlot(s.now()), providerFor(t, s, kindMacro), "us")
	macroTones(t, s)
	series := <-seen
	awaitMacroToneIdle(t, s)
	if len(series) != 5 {
		t.Fatal("prompt should drop the cached series", series)
	}
	for _, item := range series {
		if item["id"] == "cpi-yoy" {
			t.Fatal("cached series sent to the model", series)
		}
	}
	if got := macroTones(t, s); got["cpi-yoy"] != "bearish" || got["payrolls"] != "bullish" {
		t.Fatal(got)
	}
}
