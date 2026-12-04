package market

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kairotrade/internal/core"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func analystFixture(t *testing.T) []analystRecommendation {
	t.Helper()
	b, err := os.ReadFile("testdata/analyst-recommendations.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw []analystRecommendation
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAnalystNormalizationSixMonthsAndMissingFields(t *testing.T) {
	raw := analystFixture(t)
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	raw[0], raw[6] = raw[6], raw[0]
	value, err := normalizeAnalyst(raw, "NVDA", now)
	if err != nil || len(arr(value["history"])) != 6 || obj(value["latest"])["period"] != "2026-10-01" || n(obj(value["latest"])["analystCount"]) != 44 || value["priceTarget"] != nil || value["priceTargetStatus"] != "unverified" {
		t.Fatal(value, err)
	}
	for _, mode := range []string{"missing", "negative", "symbol", "future", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			raw := analystFixture(t)[:1]
			switch mode {
			case "missing":
				raw[0].Buy = nil
			case "negative":
				v := int64(-1)
				raw[0].Sell = &v
			case "symbol":
				raw[0].Symbol = "AAPL"
			case "future":
				raw[0].Period = "2027-01-01"
			case "duplicate":
				raw = append(raw, raw[0])
			}
			if _, err := normalizeAnalyst(raw, "NVDA", now); err == nil {
				t.Fatal("invalid response accepted", mode)
			}
		})
	}
	if _, err := normalizeAnalyst(nil, "NVDA", now); err == nil {
		t.Fatal("null response accepted")
	}
	empty, err := normalizeAnalyst([]analystRecommendation{}, "NVDA", now)
	if err != nil || empty["latest"] != nil || len(arr(empty["history"])) != 0 {
		t.Fatal(empty, err)
	}
}

func TestAnalystCacheOnlyRouteAndScheduledCredentialBoundary(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://finnhub.io/api/v1/stock/recommendation?symbol=NVDA" || r.Header.Get("X-Finnhub-Token") != "fixture-key" || r.Header.Get("Authorization") != "" {
			t.Error("credential or endpoint boundary", r.URL)
		}
		return jsonResponse(analystFixture(t)), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	for _, s := range []*Service{a, b} {
		s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	}
	_ = a.store().SetShared(context.Background(), publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}}}, officialStale)
	code, value := callOfficial(t, a.Analyst, "/api/analyst?symbol=NVDA")
	if code != 503 || value["code"] != "SNAPSHOT_PENDING" || calls != 0 {
		t.Fatal(code, value, calls)
	}
	p := providerFor(t, a, kindAnalyst)
	if p.Cadence(a.now()) != 12*time.Hour {
		t.Fatal(p.Cadence(a.now()))
	}
	a.syncPublicItem(context.Background(), publicSlot(a.now()), p, "NVDA")
	b.syncPublicItem(context.Background(), publicSlot(b.now()), providerFor(t, b, kindAnalyst), "NVDA")
	code, value = callOfficial(t, b.Analyst, "/api/analyst?symbol=nvda")
	if code != 200 || value["cached"] != true || value["stale"] != false || calls != 1 {
		t.Fatal(code, value, calls)
	}
	b.now = func() time.Time { return a.now().Add(25 * time.Hour) }
	code, value = callOfficial(t, b.Analyst, "/api/analyst?symbol=NVDA")
	if code != 200 || value["stale"] != true || calls != 1 {
		t.Fatal(code, value, calls)
	}
	for _, path := range []string{"/api/analyst", "/api/analyst?symbol=bad!", "/api/analyst?symbol=NVDA&symbol=AAPL"} {
		code, _ := callOfficial(t, a.Analyst, path)
		if code != 400 {
			t.Fatal(path, code)
		}
	}
	delete(a.app.Env, "FINNHUB_API_KEY")
	code, value = callOfficial(t, a.Analyst, "/api/analyst?symbol=NVDA")
	if code != 503 || value["code"] != "ANALYST_NOT_CONFIGURED" || len(a.analystIDs(context.Background())) != 0 {
		t.Fatal(code, value)
	}
	a.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	redis.FastForward(2 * time.Second)
	a.app.Client.Transport = roundTripper(func(*http.Request) (*http.Response, error) { return nil, errors.New("upstream private diagnostic") })
	if _, err := a.fetchAnalyst(context.Background(), "NVDA"); err == nil || err.Error() != "analyst source unavailable" {
		t.Fatal(err)
	}
}

// The analyst refresh lands each 12 h slot after it opens; the previous slot's rating stays current until then.
func TestAnalystStaleOnlyAfterMissedSlot(t *testing.T) {
	s := officialFixture(t, miniredis.RunT(t), func(*http.Request) (*http.Response, error) { return jsonResponse(analystFixture(t)), nil })
	s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	_ = s.store().SetShared(context.Background(), publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}}}, officialStale)
	start := time.Date(2026, 10, 29, 0, 5, 0, 0, time.UTC)
	s.now = func() time.Time { return start }
	s.syncPublicItem(context.Background(), publicSlot(start), providerFor(t, s, kindAnalyst), "NVDA")
	for _, tc := range twelveHourChecks {
		s.now = func() time.Time { return start.Add(tc.after) }
		code, value := callOfficial(t, s.Analyst, "/api/analyst?symbol=NVDA")
		if code != 200 || value["stale"] != tc.stale {
			t.Fatal("stale after", tc.after, code, value)
		}
	}
}

func TestAnalystPublicHTTPRegistration(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) {
		t.Fatal("public reader contacted upstream")
		return nil, nil
	})
	mux := http.NewServeMux()
	s.Register(mux)
	handler := core.Handler(s.app, mux)
	for _, path := range []string{"/api/form4?symbol=NVDA", "/api/analyst?symbol=NVDA"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 503 || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, response.Code, response.Body.String())
		}
	}
}

func TestAnalystCooldownsAreSharedWithNewsAndVisibleToReaders(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			redis := miniredis.RunT(t)
			calls := 0
			transport := roundTripper(func(*http.Request) (*http.Response, error) {
				calls++
				response := htmlResponse("private provider error", status)
				response.Header = http.Header{"Retry-After": []string{"120"}}
				return response, nil
			})
			a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
			for _, s := range []*Service{a, b} {
				s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
			}
			ctx := context.Background()
			_ = a.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}}}, officialStale)
			if _, err := a.fetchAnalyst(ctx, "NVDA"); err == nil {
				t.Fatal("failed source accepted")
			}
			want := time.Hour
			if status == 429 {
				want = 2 * time.Minute
			}
			cooldownKey := a.finnhubKey("cooldown")
			if status == 403 {
				cooldownKey = a.finnhubKey("cooldown:/stock/recommendation")
			}
			if ttl := redis.TTL(physicalCacheKey(cooldownKey)); ttl != want {
				t.Fatal(ttl, want)
			}
			if _, err := b.fetchAnalyst(ctx, "NVDA"); err == nil || calls != 1 {
				t.Fatal(err, calls)
			}
			if status != 403 {
				if _, err := b.loadNews(ctx, "general"); err == nil || calls != 1 {
					t.Fatal("news bypassed credential cooldown", err, calls)
				}
			}
			if len(b.analystIDs(ctx)) != 0 {
				t.Fatal("cooldown still scheduled")
			}
			code, body := callOfficial(t, b.Analyst, "/api/analyst?symbol=NVDA")
			if code != 503 || body["code"] != "ANALYST_UNAVAILABLE" || n(body["retryAfterSeconds"]) != want.Seconds() {
				t.Fatal(code, body)
			}
			_ = b.store().SetShared(ctx, publicKey(kindAnalyst, "NVDA"), M{"status": "ready", "slot": publicSlot(b.now()), "latest": M{"period": "2026-10-01"}, "history": []any{}}, publicSnapshotTTL)
			code, body = callOfficial(t, b.Analyst, "/api/analyst?symbol=NVDA")
			if code != 200 || body["code"] != "ANALYST_UNAVAILABLE" || body["stale"] != true || body["unavailable"] != true || body["latest"] == nil {
				t.Fatal(code, body)
			}
			redis.FastForward(want)
			b.now = func() time.Time { return a.now().Add(want) }
			if b.finnhubCooldown(ctx, "/stock/recommendation") != nil {
				t.Fatal("cooldown never expires")
			}
		})
	}
}

func TestFinnhubCredentialPaceIsSharedBetweenNewsAndAnalyst(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	transport := roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("X-Finnhub-Token") != "fixture-key" || r.URL.Query().Has("token") {
			t.Fatal("credential boundary", r.URL)
		}
		if r.URL.Path == "/api/v1/news" {
			return jsonResponse([]any{}), nil
		}
		return jsonResponse(analystFixture(t)), nil
	})
	a, b := officialFixture(t, redis, transport), officialFixture(t, redis, transport)
	for _, s := range []*Service{a, b} {
		s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	}
	if _, err := a.loadNews(context.Background(), "general"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if _, err := b.fetchAnalyst(ctx, "NVDA"); err == nil || calls != 1 {
		t.Fatal("credential pace bypassed", err, calls)
	}
	redis.FastForward(2 * time.Second)
	if _, err := b.fetchAnalyst(context.Background(), "NVDA"); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestAnalystOnlyRegistersAndSchedulesKnownTickers(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { t.Fatal("reader fetched upstream"); return nil, nil })
	s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	_ = s.store().SetShared(ctx, publicKey(kindSECTickers, "us"), M{"tickers": M{"NVDA": M{"cik": 1045810}, "BRK-B": M{"cik": 1067983}}}, officialStale)
	request := httptest.NewRequest(http.MethodGet, "/api/analyst?symbol=FAKETICKER", nil).WithContext(ctx)
	response := httptest.NewRecorder()
	s.Analyst(response, request)
	if response.Code != 404 || len(s.publicEntries(ctx, kindAnalyst, nil)) != 0 {
		t.Fatal(response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/analyst?symbol=BRK.B", nil).WithContext(ctx)
	response = httptest.NewRecorder()
	s.Analyst(response, request)
	entries := s.publicEntries(ctx, kindAnalyst, nil)
	if response.Code != 503 || len(entries) != 1 || entries[0] != "BRK.B" {
		t.Fatal(response.Code, entries)
	}
	s.registerPublic(ctx, kindAnalyst, []string{"FAKETICKER"}, 50)
	first, second := s.analystIDs(ctx), s.analystIDs(ctx)
	if len(first) != 1 || len(second) != 1 || first[0] == second[0] || first[0] == "FAKETICKER" || second[0] == "FAKETICKER" {
		t.Fatal(first, second)
	}
}

func TestFinnhubForbiddenRecommendationsDoNotSuppressNews(t *testing.T) {
	redis := miniredis.RunT(t)
	calls := 0
	s := officialFixture(t, redis, func(r *http.Request) (*http.Response, error) {
		calls++
		redis.FastForward(2 * time.Second)
		if r.URL.Path == "/api/v1/stock/recommendation" {
			return htmlResponse("not entitled", 403), nil
		}
		return jsonResponse([]any{}), nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "fixture-key"
	if _, err := s.fetchAnalyst(context.Background(), "NVDA"); err == nil {
		t.Fatal("forbidden recommendation accepted")
	}
	if _, err := s.loadNews(context.Background(), "general"); err != nil || calls != 2 {
		t.Fatal("endpoint entitlement suppressed news", err, calls)
	}
	if _, err := s.fetchAnalyst(context.Background(), "AAPL"); err == nil || calls != 2 {
		t.Fatal("recommendation cooldown bypassed", err, calls)
	}
}

func TestFinnhubCooldownWarningDoesNotContainCredentialMaterial(t *testing.T) {
	redis := miniredis.RunT(t)
	s := officialFixture(t, redis, func(*http.Request) (*http.Response, error) { return htmlResponse("private token diagnostic", 401), nil })
	s.app.Env["FINNHUB_API_KEY"] = "never-log-this-fixture-secret"
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(previous)
	if _, err := s.fetchAnalyst(context.Background(), "NVDA"); err == nil {
		t.Fatal("401 accepted")
	}
	var event M
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		t.Fatal(err, output.String())
	}
	if event["msg"] != "finnhub_cooldown" || n(event["status"]) != 401 || event["scope"] != "credential" || event["until"] != iso(s.now().Add(time.Hour)) {
		t.Fatal(event)
	}
	for _, secret := range []string{s.app.Env["FINNHUB_API_KEY"], hash(s.app.Env["FINNHUB_API_KEY"])[:16], "private token diagnostic"} {
		if strings.Contains(output.String(), secret) {
			t.Fatal("credential material in cooldown warning")
		}
	}
}
