package market

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestFinnhubAuthorizationBackoffDoublesAndResets(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls, answer := 0, status
			s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("", answer), nil })
			s.app.Env["FINNHUB_API_KEY"] = "fixture"
			ctx := context.Background()
			key := s.finnhubKey("cooldown")
			if status == 403 {
				key = s.finnhubKey("cooldown:/news:general")
			}
			call := func() { var out any; _ = s.finnhubJSON(ctx, "/news", url.Values{"category": {"general"}}, &out) }
			advance := func(d time.Duration) { *now = now.Add(d); redis.FastForward(d) }
			for i, want := range []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
				call()
				if calls != i+1 || redis.TTL(physicalCacheKey(key)) != want {
					t.Fatal(calls, redis.TTL(physicalCacheKey(key)), want)
				}
				advance(want - time.Second)
				call()
				if calls != i+1 {
					t.Fatal("retried early", calls)
				}
				advance(time.Second)
			}
			answer = 200
			// A valid JSON success resets the retained failure history.
			s.app.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) { calls++; return jsonResponse([]any{}), nil })
			call()
			advance(2 * time.Second)
			s.app.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("", status), nil })
			call()
			if redis.TTL(physicalCacheKey(key)) != time.Hour {
				t.Fatal("success did not reset backoff")
			}
		})
	}
}
