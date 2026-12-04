package market

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var optionFixtureNow = time.Date(2026, 10, 18, 16, 0, 0, 0, time.UTC)
var optionOwner = core.User{ID: "option-owner", Email: "owner@example.test"}

const fixtureCall = "SPY261120C00600000"
const fixturePut = "SPY261120P00600000"

func optionMetadata(symbol, side string) M {
	return M{"symbol": symbol, "underlying_symbol": "SPY", "type": side, "status": "active", "expiration_date": "2026-11-20", "strike_price": "600", "size": "100", "multiplier": "100", "open_interest": "245", "open_interest_date": "2026-10-16"}
}

func optionFixturePages(r *http.Request) *http.Response {
	if r.URL.Host == "data.alpaca.markets" {
		return jsonResponse(M{"snapshots": M{fixtureCall: M{"latestQuote": M{"bp": 4.25, "ap": 4.45, "t": "2026-10-16T19:59:59.123456789Z"}, "impliedVolatility": 0.21, "greeks": M{"gamma": 0.014}}}})
	}
	return jsonResponse(M{"option_contracts": []any{optionMetadata(fixturePut, "put"), optionMetadata(fixtureCall, "call")}})
}

func optionService(t *testing.T, transport roundTripper) (*Service, *http.ServeMux) {
	s, mux := testService(t, transport)
	s.now = func() time.Time { return optionFixtureNow }
	s.app.Env = map[string]string{"OWNER_EMAIL": optionOwner.Email, "APCA_API_KEY_ID": "PK-fixture-id", "APCA_API_SECRET_KEY": "fixture-only-secret"}
	return s, mux
}

func optionRequest(mux http.Handler, target string, user core.User) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r = r.WithContext(core.WithUser(r.Context(), user))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestOptionChainOwnerGuardBeforeNetworkAndCache(t *testing.T) {
	var calls atomic.Int32
	s, mux := optionService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return optionFixturePages(r), nil })
	for _, tc := range []struct {
		name string
		user core.User
		edit func()
		want int
	}{
		{"anonymous", core.User{}, func() {}, 401},
		{"different-user", core.User{ID: "other", Email: "other@example.test"}, func() {}, 403},
		{"missing-email", core.User{ID: optionOwner.ID}, func() {}, 403},
		{"unconfigured-owner", optionOwner, func() { delete(s.app.Env, "OWNER_EMAIL") }, 503},
		{"unconfigured-credentials", optionOwner, func() { s.app.Env["OWNER_EMAIL"] = optionOwner.Email; delete(s.app.Env, "APCA_API_SECRET_KEY") }, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.edit()
			w := optionRequest(mux, "/api/options/chain?symbol=SPY", tc.user)
			if w.Code != tc.want || calls.Load() != 0 || w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("status=%d calls=%d", w.Code, calls.Load())
			}
		})
	}
	s.app.Env["APCA_API_SECRET_KEY"], s.app.Env["OWNER_USER_ID"] = "fixture-only-secret", optionOwner.ID
	s.app.Env["OWNER_EMAIL"] = "different@example.test"
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY", core.User{ID: optionOwner.ID}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY", core.User{ID: "other", Email: s.app.Env["OWNER_EMAIL"]}); w.Code != 403 || calls.Load() != 2 {
		t.Fatal("explicit owner ID was not authoritative", w.Code, calls.Load())
	}
}

func TestOptionChainFixedRequestsNormalizationAndCache(t *testing.T) {
	var calls atomic.Int32
	s, mux := optionService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Scheme != "https" || r.Header.Get("APCA-API-KEY-ID") != "PK-fixture-id" || r.Header.Get("APCA-API-SECRET-KEY") != "fixture-only-secret" {
			t.Error("wrong fixed request authentication")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Error("missing bounded request timeout")
		}
		query := r.URL.Query()
		if query.Get("limit") != "1000" || query.Get("expiration_date_gte") != "2026-10-18" || query.Get("expiration_date_lte") != "2026-12-02" || query.Has("page_token") || query.Has("expiry_date_gte") {
			t.Error("wrong bounded expiry filter", query)
		}
		switch r.URL.Host {
		case "data.alpaca.markets":
			if r.URL.Path != "/v1beta1/options/snapshots/SPY" || query.Get("feed") != "indicative" || len(query) != 4 {
				t.Error("unexpected snapshots route", r.URL)
			}
		case "paper-api.alpaca.markets":
			if r.URL.Path != "/v2/options/contracts" || query.Get("status") != "active" || query.Get("underlying_symbols") != "SPY" || query.Has("feed") || len(query) != 5 {
				t.Error("unexpected contracts route", r.URL)
			}
		default:
			t.Error("unapproved destination")
		}
		return optionFixturePages(r), nil
	})
	first := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner)
	second := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner)
	if first.Code != 200 || second.Code != 200 || calls.Load() != 2 || first.Body.String() != second.Body.String() {
		t.Fatal(first.Code, second.Code, calls.Load(), first.Body.String())
	}
	var response optionChainResponse
	if err := json.Unmarshal(first.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Symbol != "SPY" || !response.Indicative || response.Partial || response.FetchedAt != iso(s.now()) || len(response.Expirations) != 1 || len(response.Contracts) != 2 {
		t.Fatal(response)
	}
	call, put := response.Contracts[0], response.Contracts[1]
	if call.Type != "call" || call.Bid == nil || *call.Bid != 4.25 || call.Gamma == nil || *call.Gamma != 0.014 || call.Multiplier == nil || *call.Multiplier != 100 || call.OpenInterest == nil || *call.OpenInterest != 245 || call.QuoteTime == nil || *call.QuoteTime != "2026-10-16T19:59:59.123456789Z" {
		t.Fatal(call)
	}
	if put.Bid != nil || put.Ask != nil || put.IV != nil || put.Gamma != nil || put.QuoteTime != nil {
		t.Fatal("missing snapshot was synthesized", put)
	}
	if strings.Contains(first.Body.String(), "fixture-only-secret") || strings.Contains(first.Body.String(), "PK-fixture-id") {
		t.Fatal("credential disclosure")
	}
	// Even a populated owner cache cannot be read by a different verified user.
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY", core.User{ID: "other", Email: "other@example.test"}); w.Code != 403 || calls.Load() != 2 {
		t.Fatal(w.Code, calls.Load())
	}
}

func TestOptionChainQueryBoundsAndExactExpiration(t *testing.T) {
	var calls atomic.Int32
	_, mux := optionService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		q := r.URL.Query()
		if q.Get("expiration_date") != "2026-11-20" || q.Has("expiration_date_gte") || q.Has("expiration_date_lte") {
			t.Error(q)
		}
		return optionFixturePages(r), nil
	})
	for _, query := range []string{"", "symbol=spy", "symbol=SPY/../../account", "symbol=SPY&symbol=QQQ", "symbol=SPY&expiration=2026-02-30", "symbol=SPY&expiration=2026-10-17", "symbol=SPY&expiration=2027-04-17", "symbol=SPY&expiration=2026-11-20&expiration=2026-11-21"} {
		w := optionRequest(mux, "/api/options/chain?"+query, optionOwner)
		if w.Code != 400 || calls.Load() != 0 {
			t.Fatal(query, w.Code, calls.Load())
		}
	}
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY&expiration=2026-11-20", optionOwner); w.Code != 200 || calls.Load() != 2 {
		t.Fatal(w.Code, calls.Load())
	}
}

func TestOptionChainRateLimitCooldownAcrossSymbols(t *testing.T) {
	var calls atomic.Int32
	_, mux := optionService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"120"}}, Body: io.NopCloser(strings.NewReader(`private-upstream-body`))}, nil
	})
	for _, symbol := range []string{"SPY", "QQQ", "SPY"} {
		w := optionRequest(mux, "/api/options/chain?symbol="+symbol, optionOwner)
		if w.Code != 429 || w.Header().Get("Retry-After") != "120" || !strings.Contains(w.Body.String(), "OPTIONS_RATE_LIMITED") || strings.Contains(w.Body.String(), "private-upstream-body") {
			t.Fatal(w.Code, w.Header(), w.Body.String())
		}
	}
	if calls.Load() != 1 {
		t.Fatal("rate-limit retry", calls.Load())
	}
}

func TestOptionChainRejectsRedirectsAndMalformedSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		length int64
	}{
		{"redirect", 302, "sensitive redirect", -1},
		{"credentials", 401, "sensitive credential error", -1},
		{"permission", 403, "sensitive permission error", -1},
		{"too-large-header", 200, "{}", optionBodyLimit + 1},
		{"too-large-body", 200, strings.Repeat(" ", optionBodyLimit+1), -1},
		{"malformed-json", 200, `{"snapshots":{}}{}`, -1},
		{"wrong-schema", 200, `{"snapshots":[]}`, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			_, mux := optionService(t, func(*http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://unapproved.invalid/secret"}}, Body: io.NopCloser(strings.NewReader(tc.body)), ContentLength: tc.length}, nil
			})
			w := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner)
			maxCalls := int32(1)
			if tc.name == "wrong-schema" {
				maxCalls = 2
			}
			if w.Code != 503 || calls.Load() > maxCalls || strings.Contains(w.Body.String(), "sensitive") || strings.Contains(w.Body.String(), "unapproved.invalid") {
				t.Fatal(w.Code, calls.Load(), w.Body.String())
			}
		})
	}
}

func TestOptionChainCoalescesAndIsolatesCanceledCaller(t *testing.T) {
	entered, proceed := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	_, mux := optionService(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-proceed:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return optionFixturePages(r), nil
	})
	ctx, cancel := context.WithCancel(core.WithUser(context.Background(), optionOwner))
	defer cancel()
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		r := httptest.NewRequest("GET", "/api/options/chain?symbol=SPY", nil).WithContext(ctx)
		mux.ServeHTTP(httptest.NewRecorder(), r)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("load did not start")
	}
	cancel()
	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("caller did not cancel")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner); w.Code != 200 {
				t.Error(w.Code)
			}
		}()
	}
	close(proceed)
	wg.Wait()
	if calls.Load() != 2 {
		t.Fatal("duplicate or canceled shared source", calls.Load())
	}
}

func TestOptionChainConfiguredCacheOutageFailsClosed(t *testing.T) {
	var calls atomic.Int32
	s, mux := optionService(t, func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, errors.New("must not call") })
	s.app.Cache = core.NewCache("not-a-valid-redis-url")
	t.Cleanup(func() { s.app.Cache.Close() })
	w := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner)
	if w.Code != 503 || calls.Load() != 0 {
		t.Fatal(w.Code, calls.Load())
	}
}

func TestNormalizeOptionChainPartialAndFiniteMetadata(t *testing.T) {
	meta := optionMetadata(fixtureCall, "call")
	delete(meta, "multiplier") // Size alone does not identify an adjusted contract's multiplier.
	meta["open_interest"], meta["open_interest_date"] = "-4", "2027-01-01"
	bad := optionMetadata("SPY261120P00605000", "put") // Metadata strike contradicts OCC identity.
	page := M{"option_contracts": []any{meta, bad}, "next_page_token": "not-followed"}
	snapshot := M{"snapshots": M{fixtureCall: M{"latestQuote": M{"bp": -1, "ap": math.Inf(1), "t": "2027-01-01T00:00:00Z"}, "impliedVolatility": "0.4", "greeks": M{"gamma": math.NaN()}}, "QQQ261120C00600000": M{}}}
	response, err := normalizeOptionChain(optionSelection{symbol: "SPY", from: "2026-10-18", to: "2026-12-02"}, snapshot, page, optionFixtureNow)
	if err != nil || !response.Partial || len(response.Contracts) != 1 {
		t.Fatal(response, err)
	}
	row := response.Contracts[0]
	if row.Multiplier != nil || row.Bid != nil || row.Ask != nil || row.QuoteTime != nil || row.OpenInterest != nil || row.OpenInterestDate != nil || row.IV != nil || row.Gamma != nil {
		t.Fatal("invented or invalid values", row)
	}
	if _, err := json.Marshal(response); err != nil {
		t.Fatal("nonfinite result", err)
	}
	for _, count := range []int{1001} {
		rows := make([]any, count)
		if _, err := normalizeOptionChain(optionSelection{}, M{"snapshots": M{}}, M{"option_contracts": rows}, optionFixtureNow); err == nil {
			t.Fatal("unbounded contract page")
		}
	}
}

func TestOptionStrikeWindowRounding(t *testing.T) {
	for _, tc := range []struct {
		spot     float64
		from, to int
	}{
		{416.74, 315, 525}, {99.3, 74, 124}, {1234, 900, 1500}, {0.5, 0, 1}, {10000000, 7500000, 12500000},
	} {
		if from, to := optionStrikeWindow(tc.spot); from != tc.from || to != tc.to {
			t.Error(tc.spot, from, to)
		}
	}
}

func TestOptionChainSpotWindowOnBothRequestsAndCacheKey(t *testing.T) {
	var seen []url.Values
	var mu sync.Mutex
	_, mux := optionService(t, func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		seen = append(seen, r.URL.Query())
		mu.Unlock()
		return optionFixturePages(r), nil
	})
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY&spot=416.74", optionOwner); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	// 416.74 and 421 both round to 420: same window, so the cache serves the second call.
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY&spot=421", optionOwner); w.Code != 200 || len(seen) != 2 {
		t.Fatal(w.Code, len(seen))
	}
	for _, q := range seen {
		if q.Get("strike_price_gte") != "315" || q.Get("strike_price_lte") != "525" || q.Get("limit") != "1000" || q.Has("page_token") {
			t.Error(q)
		}
	}
	// A different window is a different entry; no spot sends no strike params and shares neither.
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY&spot=600", optionOwner); w.Code != 200 || len(seen) != 4 || seen[2].Get("strike_price_gte") != "450" {
		t.Fatal(w.Code, len(seen))
	}
	if w := optionRequest(mux, "/api/options/chain?symbol=SPY", optionOwner); w.Code != 200 || len(seen) != 6 || seen[4].Has("strike_price_gte") || seen[4].Has("strike_price_lte") || seen[5].Has("strike_price_gte") {
		t.Fatal(w.Code, len(seen))
	}
}

func TestOptionChainRejectsBadSpot(t *testing.T) {
	var calls atomic.Int32
	_, mux := optionService(t, func(r *http.Request) (*http.Response, error) { calls.Add(1); return optionFixturePages(r), nil })
	for _, spot := range []string{"", "abc", "0", "-5", "NaN", "Inf", "1e999", "10000001", "1&spot=2"} {
		if w := optionRequest(mux, "/api/options/chain?symbol=SPY&spot="+spot, optionOwner); w.Code != 400 || !strings.Contains(w.Body.String(), "INVALID_OPTION_QUERY") || calls.Load() != 0 {
			t.Fatal(spot, w.Code, calls.Load())
		}
	}
}
