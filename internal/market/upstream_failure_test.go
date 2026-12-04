package market

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestQuoteRateLimitStopsPassAndKeepsStale(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		calls++
		return htmlResponse("private upstream body", 429), nil
	})
	cache := core.NewCache("redis://" + redis.Addr())
	defer cache.Close()
	s.app.Cache = cache
	ctx := context.Background()
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	_ = cache.SetShared(ctx, publicKey(kindQuote, "NVDA"), M{"price": 105, "slot": 1}, publicSnapshotTTL)
	p := publicProvider{kindQuote, publicSnapshotTTL, s.quoteIDs, s.fetchQuote, nil}
	for range 2 {
		s.syncYahooPass(ctx, publicSlot(s.now()), p)
		redis.FastForward(11 * time.Minute)
	}
	if calls != 1 {
		t.Fatalf("429 pass and ten-minute retry made %d quote requests, want 1", calls)
	}
	if _, v := request(t, mux, "/api/quotes?symbols=NVDA"); obj(obj(v["quotes"])["NVDA"])["price"] != float64(105) {
		t.Fatal(v)
	}
	if !strings.Contains(logs.String(), `"lane":"quote"`) || !strings.Contains(logs.String(), `"error_class":"rate_limited"`) {
		t.Fatal(logs.String())
	}
}

func TestSparkPassLogsScheduledIDsAndCursor(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("spark fetched upstream")
		return nil, nil
	})
	ctx := context.Background()
	slot := publicSlot(s.now())
	if err := s.store().SetShared(ctx, publicKey(kindSpark, "XLE:1mo")+":attempt", M{"slot": slot}, publicRetryDelay); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	p := publicProvider{kindSpark, publicSnapshotTTL, func(context.Context) []string { return []string{"XLE:1mo", "SPY:1mo"} }, func(context.Context, string) (M, error) {
		return M{"SPY": M{"timestamp": []any{1}, "close": []any{100}}}, nil
	}, nil}
	s.syncYahooPass(ctx, slot, p)
	if !strings.Contains(logs.String(), `"scheduled_ids":["XLE:1mo","SPY:1mo"]`) || !strings.Contains(logs.String(), `"ids":1`) || !strings.Contains(logs.String(), `"cursor_last":"SPY:1mo"`) {
		t.Fatal(logs.String())
	}
}

func TestPacedYahooDoesNotRetryRateLimit(t *testing.T) {
	for _, lane := range []string{"daily", "fallback"} {
		t.Run(lane, func(t *testing.T) {
			calls := 0
			s, _ := testService(t, func(*http.Request) (*http.Response, error) { calls++; return htmlResponse("private", 429), nil })
			var err error
			if lane == "daily" {
				_, err = s.fetchDailyOHLCV(context.Background(), "NVDA", "1y")
			} else {
				_, err = s.dailyFallback(context.Background(), barInput{"NVDA", "US", "1d", 100})
			}
			if !errors.Is(err, errOHLCVRateLimited) || calls != 1 {
				t.Fatalf("err=%v calls=%d, want one request", err, calls)
			}
		})
	}
}

func TestYahooStopLogsAreBounded(t *testing.T) {
	for _, lane := range []string{"daily", "research", "spark"} {
		t.Run(lane, func(t *testing.T) {
			s, _ := testService(t, func(*http.Request) (*http.Response, error) {
				return htmlResponse("https://private.invalid/?token=secret", 429), nil
			})
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			s.app.Logger = logger
			old := slog.Default()
			slog.SetDefault(logger)
			defer slog.SetDefault(old)
			ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
			switch lane {
			case "daily":
				s.syncDailyOHLCV(ctx)
			case "research":
				_, _ = s.ResearchDailyQuote(ctx, "NVDA")
			case "spark":
				p := s.publicProviders()[0].(batchProvider)
				s.syncPublicBatches(ctx, publicSlot(s.now(), p.Cadence(s.now())), p, []string{"NVDA:1d"})
			}
			if !strings.Contains(logs.String(), `"msg":"yahoo_stopped"`) || !strings.Contains(logs.String(), `"lane":"`+lane+`"`) {
				t.Fatal(logs.String())
			}
			if strings.Contains(logs.String(), "https://") || strings.Contains(logs.String(), "secret") || strings.Contains(logs.String(), "private") {
				t.Fatal(logs.String())
			}
		})
	}
}

func TestHangingQuotesLeaveNextNewsAndSparkSlot(t *testing.T) {
	now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	quotes, news, sparks := 0, 0, 0
	paths := []string{}
	s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/chart/") {
			quotes++
			paths = append(paths, r.URL.Path)
			// Emulate each six-second quote timeout without spending six seconds per request.
			now = now.Add(6 * time.Second)
			ctx, cancel := context.WithTimeout(r.Context(), time.Millisecond)
			defer cancel()
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if r.URL.Host == "finnhub.io" {
			news++
			return jsonResponse([]any{}), nil
		}
		if strings.Contains(r.URL.Path, "/spark") {
			sparks++
		}
		return jsonResponse(M{}), nil
	})
	s.now = func() time.Time { return now }
	s.app.Env["FINNHUB_API_KEY"] = "test-key"
	ctx := context.Background()
	// Reserve unrelated sources and all but one news category to isolate the scheduled lanes.
	for _, p := range s.publicProviders() {
		if p.Kind() == kindQuote || p.Kind() == kindSpark {
			continue
		}
		for _, id := range p.IDs(ctx) {
			if p.Kind() == kindNews && id == "general" {
				continue
			}
			_ = s.store().SetShared(ctx, publicKey(p.Kind(), id)+":attempt", M{"slot": publicSlot(now.Add(time.Hour), p.Cadence(now))}, time.Hour)
		}
	}
	s.refreshScheduledPublic(ctx)
	firstQuotes := quotes
	if firstQuotes == 0 || firstQuotes > 6 {
		t.Fatalf("quote pass made %d hanging requests, want at most 6", firstQuotes)
	}
	now = now.Add(11 * time.Minute)
	// Expire attempt markers too: the persisted cursor must still resume past the first failed id.
	for _, id := range s.quoteIDs(ctx) {
		_ = s.app.Cache.Delete(ctx, publicKey(kindQuote, id)+":attempt")
	}
	// Raw news cache has a one-minute TTL; remove it to emulate the next scheduled slot.
	_ = s.app.Cache.Delete(ctx, "data:market:news:general")
	s.refreshScheduledPublic(ctx)
	if news != 2 || sparks < 2 || quotes <= firstQuotes || paths[firstQuotes] == paths[0] {
		t.Fatalf("news=%d spark=%d quotes=%d first=%d", news, sparks, quotes, firstQuotes)
	}
}
