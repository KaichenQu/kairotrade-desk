package market

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestFinnhubWaitHonoursCredentialAndEndpointCooldowns(t *testing.T) {
	for _, scope := range []string{"cooldown", "cooldown:/stock/profile2"} {
		t.Run(scope, func(t *testing.T) {
			s, _ := testService(t, func(*http.Request) (*http.Response, error) { return jsonResponse(M{"marketCapitalization": 400}), nil })
			s.app.Env["FINNHUB_API_KEY"] = "fixture"
			s.now = time.Now
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			until := time.Now().Add(80 * time.Millisecond)
			if err := s.app.Cache.SetShared(ctx, s.finnhubKey(scope), M{"until": iso(until)}, time.Second); err != nil {
				t.Fatal(err)
			}
			if err := WaitFinnhub(ctx, s.app, "/stock/profile2", nil); err != nil || time.Now().Before(until.Add(-time.Millisecond)) {
				t.Fatal(err, time.Now(), until)
			}
			var profile M
			if err := s.FinnhubJSON(ctx, "/stock/profile2", nil, &profile); err != nil {
				t.Fatal(err)
			}
		})
	}
	s, _ := testService(t, func(*http.Request) (*http.Response, error) { t.Fatal("network during long cooldown"); return nil, nil })
	s.app.Env["FINNHUB_API_KEY"] = "fixture"
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s.app.Cache.SetShared(ctx, s.finnhubKey("cooldown"), M{"until": iso(time.Now().Add(time.Hour))}, time.Hour)
	if err := WaitFinnhub(ctx, s.app, "/stock/profile2", nil); !errors.Is(err, core.ErrSourceCooldown) {
		t.Fatal(err)
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	if err := WaitFinnhub(canceled, s.app, "/stock/profile2", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := WaitFinnhub(ctx, &core.App{}, "/news", nil); !errors.Is(err, core.ErrCacheUnavailable) {
		t.Fatal(err)
	}
}
