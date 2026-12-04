package market

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestScheduledSparkRegistryStopsAndBudgets(t *testing.T) {
	for _, limited := range []bool{true, false} {
		t.Run(fmt.Sprint(limited), func(t *testing.T) {
			now := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
			calls, news := 0, 0
			seen := []string{}
			s, _ := testService(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "finnhub.io" {
					news++
					return jsonResponse([]any{}), nil
				}
				if r.URL.Query().Get("interval") == "1d" && strings.Contains(r.URL.Path, "/spark") {
					calls++
					seen = append(seen, r.URL.Query().Get("symbols"))
					if limited {
						return htmlResponse("private", 429), nil
					}
					now = now.Add(2 * time.Second)
					return nil, context.DeadlineExceeded
				}
				return jsonResponse(M{}), nil
			})
			s.now = func() time.Time { return now }
			s.app.Env["FINNHUB_API_KEY"] = "test"
			ctx := context.Background()
			ids := []string{}
			for i := 0; i < 50; i++ {
				ids = append(ids, fmt.Sprintf("REG%d:1mo", i))
			}
			_ = s.store().SetShared(ctx, publicKey("registry", kindSpark), ids, publicRegistryTTL)
			for _, p := range s.publicProviders() {
				for _, id := range p.IDs(ctx) {
					if p.Kind() == kindSpark && !strings.HasSuffix(id, ":1d") || p.Kind() == kindNews && id == "general" {
						continue
					}
					_ = s.store().SetShared(ctx, publicKey(p.Kind(), id)+":attempt", M{"slot": publicSlot(now.Add(time.Hour), p.Cadence(now))}, time.Hour)
				}
			}
			s.refreshScheduledPublic(ctx)
			first := calls
			if limited {
				if calls != 1 {
					t.Fatalf("429 spark calls=%d, want 1", calls)
				}
				return
			}
			if elapsed := now.Sub(time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)); elapsed > 30*time.Second {
				t.Fatalf("spark pass delayed news by %s", elapsed)
			}
			now = time.Date(2026, 10, 30, 14, 2, 0, 0, time.UTC)
			_ = s.app.Cache.Delete(ctx, "data:market:news:general")
			other := New(&core.App{Cache: s.app.Cache, Env: s.app.Env, Client: s.app.Client})
			other.now = s.now
			other.refreshScheduledPublic(ctx)
			if news != 2 || calls <= first || seen[first] == seen[0] {
				t.Fatalf("news=%d calls=%d first=%d seen=%v", news, calls, first, seen)
			}
		})
	}
}

func TestQuoteBudgetEdgeAndIdleLogs(t *testing.T) {
	now := time.Now()
	s, _ := testService(t, func(*http.Request) (*http.Response, error) { return jsonResponse(quoteValue()), nil })
	s.now = func() time.Time { return now }
	var logs bytes.Buffer
	s.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	p := publicProvider{kindQuote, publicSnapshotTTL, func(context.Context) []string { return []string{"AAPL", "MSFT"} }, func(ctx context.Context, id string) (M, error) {
		now = now.Add(25 * time.Second)
		return s.fetchQuote(ctx, id)
	}, nil}
	ctx := context.Background()
	slot := publicSlot(now)
	s.syncYahooPass(ctx, slot, p)
	if hit, _ := s.store().Get(ctx, publicKey(kindQuote, "MSFT")+":attempt", nil); hit || strings.Contains(logs.String(), "public_sync_failed") {
		t.Fatal("budget edge booked a false attempt", logs.String())
	}
	if !strings.Contains(logs.String(), `"ids":1`) {
		t.Fatal(logs.String())
	}
	for _, id := range []string{"AAPL", "MSFT"} {
		_ = s.store().SetShared(ctx, publicKey(kindQuote, id)+":attempt", M{"slot": slot}, publicSnapshotTTL)
	}
	logs.Reset()
	s.syncYahooPass(ctx, slot, p)
	if logs.Len() != 0 {
		t.Fatal("idle pass logged", logs.String())
	}
}

func TestDailyFailureLogDoesNotExposeURL(t *testing.T) {
	s, _ := testService(t, func(*http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "GET", URL: "https://private.invalid/?token=secret", Err: errors.New("transport")}
	})
	_ = s.store().SetShared(context.Background(), ohlcvPrefix+"backfill:universe", []string{"NVDA"}, ohlcvTTL)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	s.app.Logger = logger
	old := slog.Default()
	slog.SetDefault(logger)
	defer slog.SetDefault(old)
	s.syncDailyOHLCV(context.Background())
	if strings.Contains(logs.String(), "https://") || strings.Contains(logs.String(), "secret") || !strings.Contains(logs.String(), `"error_class":"upstream"`) {
		t.Fatal(logs.String())
	}
}
