package market

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestResearchDailyQuoteRechecksStopAfterPacing(t *testing.T) {
	calls, waits := 0, 0
	s, _, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return nil, nil })
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	sharedDaily(t, s, "requestAt", iso(*now))
	s.ohlcvSleep = func(ctx context.Context, d time.Duration) error {
		waits++
		*now = now.Add(d)
		return s.store().SetShared(ctx, ohlcvPrefix+"stopped", true, 15*time.Minute)
	}
	if _, err := s.ResearchDailyQuote(ctx, "NVDA"); !errors.Is(err, core.ErrSourceCooldown) || calls != 0 || waits != 1 {
		t.Fatal(err, calls, waits)
	}
}

func TestResearchDailyQuoteCircuitSetsStop(t *testing.T) {
	s, redis, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		return nil, &core.CircuitOpenError{Host: "query1.finance.yahoo.com"}
	})
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	if _, err := s.ResearchDailyQuote(ctx, "NVDA"); !errors.Is(err, core.ErrCircuitOpen) {
		t.Fatal(err)
	}
	if ttl := redis.TTL(physicalCacheKey(ohlcvPrefix + "stopped")); ttl != 15*time.Minute {
		t.Fatal(ttl)
	}
}
