package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"kairotrade/internal/core"
)

func TestPublicSnapshotResponseCache(t *testing.T) {
	s := officialFixture(t, miniredis.RunT(t), func(*http.Request) (*http.Response, error) {
		t.Fatal("public read reached upstream")
		return nil, nil
	})
	s.app.Env["FINNHUB_API_KEY"] = "test-key"
	s.now = func() time.Time { return time.Date(2026, 10, 19, 14, 0, 0, 0, time.UTC) }
	seed := func(kind, id string, value M) {
		value["slot"], value["fetchedAt"] = publicSlot(s.now()), iso(s.now())
		if err := s.store().SetShared(context.Background(), publicKey(kind, id), value, publicSnapshotTTL); err != nil {
			t.Fatal(err)
		}
	}
	seed(kindMacro, "us", M{"status": "ready", "items": []any{}})
	seed(kindCalendar, "us", M{"status": "ready", "items": []any{}})
	seed(kindCOT, "us", M{"status": "ready", "items": M{"ES": M{"reports": []any{}}}})
	seed(kindSECTickers, "us", M{"tickers": M{"NVDA": M{"cik": 1}}})
	seed(kindSECFilings, "0000000001", M{"status": "ready", "items": []any{}})
	seed(kindSECForm4, "0000000001", M{"status": "ready", "items": []any{}})
	seed(kindAnalyst, "NVDA", M{"status": "ready", "items": []any{}})
	seed(kindNews, "general", M{"articles": []any{}})
	for _, sector := range sectors {
		seed(kindQuote, sector.ticker, M{"price": 105, "prevClose": 100, "changePct": 5, "asOf": iso(s.now())})
	}
	seed(kindSpark, "NVDA:1d", M{"NVDA": M{"close": []any{100}}})
	seed(kindSpark, "NVDA:1mo", M{"NVDA": M{"close": []any{100}}})
	mux := http.NewServeMux()
	s.Register(mux)
	handler := core.Handler(s.app, mux)
	for _, tc := range []struct{ path, cache string }{
		{"/api/macro", "300"},
		{"/api/calendar", "300"},
		{"/api/cot?symbol=ES", "300"},
		{"/api/filings?symbol=NVDA", "300"},
		{"/api/form4?symbol=NVDA", "300"},
		{"/api/analyst?symbol=NVDA", "300"},
		{"/api/disclosures?lang=en", "300"},
		{"/api/agent-watch", "300"},
		{"/api/agent-watch?source=quiver-ai", "300"},
		{"/api/quotes?symbols=XLK", "300"},
		{"/api/market-heatmap", "300"},
		{"/api/spark?symbols=NVDA&range=1d", "150"},
		{"/api/spark?symbols=NVDA&range=1mo", "300"},
		{"/api/news", "120"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				for _, identity := range []string{"anonymous", "user", "bearer", "cookie"} {
					r := httptest.NewRequest(method, tc.path, nil)
					switch identity {
					case "user":
						r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "member"}))
					case "bearer":
						r.Header.Set("Authorization", "Bearer invalid")
					case "cookie":
						r.Header.Set("Cookie", "session=example")
					}
					w := httptest.NewRecorder()
					handler.ServeHTTP(w, r)
					want := "no-store"
					if identity == "anonymous" {
						want = "public, max-age=" + tc.cache
					}
					if w.Code != 200 || w.Header().Get("Cache-Control") != want {
						t.Fatalf("%s: status=%d cache=%q want=%q body=%s", identity, w.Code, w.Header().Get("Cache-Control"), want, w.Body)
					}
					vary := strings.Join(w.Header().Values("Vary"), ",")
					if !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Authorization") || !strings.Contains(vary, "Cookie") {
						t.Fatalf("identity variants missing: %s", vary)
					}
				}
			}
		})
	}
}

func TestSnapshotSettingCookieStaysNoStore(t *testing.T) {
	s, _ := testService(t, nil)
	handler := s.publicRead(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "example"})
		core.JSON(w, http.StatusOK, M{"status": "ready"})
	})
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequest(http.MethodGet, "/api/macro", nil))
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestPendingSnapshotsStayNoStoreUntilReady(t *testing.T) {
	for _, tc := range []struct{ path, kind, id, cache string }{
		{"/api/quotes?symbols=NVDA", kindQuote, "NVDA", "300"},
		{"/api/quotes?symbols=XLK,NVDA", kindQuote, "NVDA", "300"},
		{"/api/spark?symbols=NVDA&range=1d", kindSpark, "NVDA:1d", "150"},
		{"/api/spark?symbols=XLK,NVDA&range=1d", kindSpark, "NVDA:1d", "150"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, mux := testService(t, func(*http.Request) (*http.Response, error) {
				t.Fatal("pending read reached upstream")
				return nil, nil
			})
			s.now = func() time.Time { return time.Date(2026, 10, 19, 14, 0, 0, 0, time.UTC) }
			seed := func(id string) {
				if err := s.store().SetShared(context.Background(), publicKey(tc.kind, id), M{"fetchedAt": iso(s.now()), "slot": publicSlot(s.now())}, publicSnapshotTTL); err != nil {
					t.Fatal(err)
				}
			}
			seed(strings.Replace(tc.id, "NVDA", "XLK", 1))
			for _, ready := range []bool{false, true} {
				if ready {
					seed(tc.id)
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
				want := "no-store"
				if ready {
					want = "public, max-age=" + tc.cache
				}
				if w.Code != 200 || w.Header().Get("Cache-Control") != want {
					t.Fatal(ready, w.Code, w.Header(), w.Body)
				}
			}
		})
	}
}

func TestIntradayCacheExpiresAtSnapshotSlotBoundary(t *testing.T) {
	s, mux := testService(t, nil)
	for _, tc := range []struct {
		name, at, cache string
	}{
		{"slot start", "2026-10-19T14:00:00Z", "public, max-age=150"},
		{"near slot end", "2026-10-19T14:02:20Z", "public, max-age=10"},
		{"last half second", "2026-10-19T14:02:29.5Z", "no-store"},
		{"next slot start", "2026-10-19T14:02:30Z", "public, max-age=150"},
		{"before fast session", "2026-10-19T03:59:00-04:00", "public, max-age=60"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.now = func() time.Time { return parseISO(tc.at) }
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/spark?range=1d", nil))
			if w.Code != 200 || w.Header().Get("Cache-Control") != tc.cache {
				t.Fatal(w.Code, w.Header(), tc.cache)
			}
		})
	}
}

func TestPartialHeatmapStaysNoStoreUntilComplete(t *testing.T) {
	s, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("heatmap read reached upstream")
		return nil, nil
	})
	for i, sector := range sectors {
		value := M{"price": 105, "prevClose": 100, "changePct": 5, "asOf": iso(s.now()), "fetchedAt": iso(s.now()), "slot": publicSlot(s.now())}
		if err := s.store().SetShared(context.Background(), publicKey(kindQuote, sector.ticker), value, publicSnapshotTTL); err != nil {
			t.Fatal(err)
		}
		if i != 0 && i != len(sectors)-1 {
			continue
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/market-heatmap", nil))
		want, status := "no-store", "partial"
		if i == len(sectors)-1 {
			want, status = "public, max-age=300", "ready"
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != want || !strings.Contains(w.Body.String(), `"status":"`+status+`"`) {
			t.Fatal(w.Code, w.Header(), w.Body)
		}
	}
}

func TestIntradayCacheAccountsForResponseTime(t *testing.T) {
	for _, tc := range []struct {
		delay time.Duration
		cache string
	}{{5 * time.Second, "public, max-age=5"}, {11 * time.Second, "no-store"}} {
		t.Run(tc.delay.String(), func(t *testing.T) {
			s, _ := testService(t, nil)
			now := parseISO("2026-10-19T14:02:20Z")
			s.now = func() time.Time { return now }
			handler := s.publicRead(func(w http.ResponseWriter, r *http.Request) {
				now = now.Add(tc.delay)
				core.JSON(w, http.StatusOK, M{})
			})
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodGet, "/api/spark?range=1d", nil))
			if w.Header().Get("Cache-Control") != tc.cache {
				t.Fatal(w.Header(), tc.cache)
			}
		})
	}
}

func TestPersonalizedPublicReadsStayNoStore(t *testing.T) {
	s, mux := optionService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("personalized read reached upstream")
		return nil, nil
	})
	ctx := context.Background()
	index := ohlcvIndex{"watchlist": {Watchlist: [][2]string{{"CL1!", "NYMEX"}}, VerifiedRoots: []string{"NYMEX:CL1!"}}}
	if err := s.store().SetShared(ctx, seriesIndexKey, index, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	series := mergeSeries(ohlcvSeries{}, M{"bars": []any{seriesBar(s.now(), 102)}}, seriesKeep, s.now(), false)
	if err := s.store().SetShared(ctx, seriesKey("NYMEX", "CL1!", "5m"), series, ohlcvTTL); err != nil {
		t.Fatal(err)
	}
	for _, user := range []core.User{{}, optionOwner} {
		config := optionRequest(mux, "/api/config", user)
		if config.Code != 200 || config.Header().Get("Cache-Control") != "no-store" || strings.Contains(config.Body.String(), `"optionsChain":true`) != (user.ID != "") {
			t.Fatal("config cache boundary", config.Code, config.Header(), config.Body)
		}
		bars := optionRequest(mux, "/api/bars?exchange=NYMEX&symbol=CL1!&interval=5m&nBars=1", user)
		// A guest is asked to sign in for a series only the owner's watchlist fills.
		want, cache := 401, "private, no-store"
		if user.ID != "" {
			want, cache = 200, "no-store"
		}
		if bars.Code != want || bars.Header().Get("Cache-Control") != cache {
			t.Fatal("bars cache boundary", bars.Code, bars.Header(), bars.Body)
		}
	}
}

func TestSnapshotErrorsAndPersonalizedRoutesStayNoStore(t *testing.T) {
	_, mux := testService(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("uncached read reached upstream")
		return nil, nil
	})
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/config"},
		{"GET", "/api/bars?symbol=NVDA&exchange=US&interval=1d"},
		{"GET", "/api/options/chain?symbol=NVDA"},
		{"GET", "/api/macro"},
		{"GET", "/api/market-heatmap"},
		{"GET", "/api/analyst?symbol=NVDA"},
		{"GET", "/api/calendar?days=0"},
		{"GET", "/api/disclosures?refresh=1"},
		{"GET", "/api/agent-watch?source=kalshi-fed&refresh=1"},
		{"POST", "/api/agent-watch?source=kalshi-fed&refresh=1"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if got := w.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
				t.Fatalf("status=%d cache=%q body=%s", w.Code, got, w.Body)
			}
		})
	}
}
