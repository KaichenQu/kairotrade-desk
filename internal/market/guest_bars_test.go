package market

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"kairotrade/internal/core"
)

func guestRead(t *testing.T, mux http.Handler, target string) (*httptest.ResponseRecorder, M) {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	var v M
	if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
		t.Fatal(w.Body.String(), e)
	}
	return w, v
}

// Only a signed-in read registers or fetches an id, so a signed-out read of an id nothing else fills is the sign-in
// state rather than a wait that never ends; what a guest can already read, or the scheduler fills, is unchanged.
func TestGuestReadOfAnIDNothingFillsAsksForSignIn(t *testing.T) {
	for _, route := range []string{"/api/bars?nBars=300&", "/api/price-action/structures?"} {
		s, mux := newFallbackFixture(t)
		sharedDaily(t, s, "US:KO:1d", storedBars(s, 7))
		sharedDaily(t, s, "US:NVDA:1d", storedBars(s, 9))
		for _, query := range []string{"symbol=KO&exchange=NYSE&interval=15m", "symbol=KO&exchange=NYSE&interval=1w"} {
			w, v := guestRead(t, mux, route+query)
			if w.Code != 401 || v["code"] != "AUTH_REQUIRED" || w.Header().Get("Cache-Control") != "private, no-store" || len(s.kicks) != 0 {
				t.Fatal(route, query, w.Code, v, w.Header().Get("Cache-Control"))
			}
		}
		// The US store's dailies, a tile's and a listing's, still answer.
		for _, query := range []string{"symbol=KO&exchange=NYSE&interval=1d", "symbol=NVDA&exchange=NASDAQ&interval=1d", "symbol=KO&exchange=US&interval=1d"} {
			if w, v := guestRead(t, mux, route+query); w.Code != 200 {
				t.Fatal(route, query, w.Code, v)
			}
		}
		// The scheduler fills these for everyone, so a guest waits: a default series, a store ticker's daily, a
		// registered id.
		futures := ""
		for _, root := range futuresSeries {
			futures = root + ":15m"
			break
		}
		parts := strings.Split(futures, ":")
		if code, v := signedInRequest(t, mux, route+"symbol=KO&exchange=NYSE&interval=15m"); code != 503 || v["code"] != "SNAPSHOT_PENDING" || !slices.Contains(s.publicEntries(t.Context(), kindBars, nil), "NYSE:KO:15m") {
			t.Fatal("signed in", route, code, v)
		}
		for _, query := range []string{"symbol=" + parts[1] + "&exchange=" + parts[0] + "&interval=15m", "symbol=SPY&exchange=US&interval=1d", "symbol=KO&exchange=NYSE&interval=15m"} {
			if w, v := guestRead(t, mux, route+query); w.Code != 503 || v["code"] != "SNAPSHOT_PENDING" {
				t.Fatal("produced", route, query, w.Code, v)
			}
		}
	}
}

// A read while the id's fetch is still queued or running comes back in seconds too, not in a minute.
func TestReadDuringAFetchInFlightRetriesSoon(t *testing.T) {
	for _, route := range []string{"/api/bars?nBars=300&", "/api/price-action/structures?"} {
		s, mux := newFallbackFixture(t)
		target := route + "symbol=KO&exchange=NYSE&interval=15m"
		if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 1 {
			t.Fatal("first", route, code, v)
		}
		if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 1 {
			t.Fatal("queued", route, code, v)
		}
		// The consumer has taken it and is fetching.
		kick := <-s.kicks
		if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != kickedRetrySeconds || len(s.kicks) != 0 {
			t.Fatal("running", route, code, v)
		}
		s.completeKick(kick.pending())
		// Done without a snapshot: the failed attempt's wait is unchanged.
		ctx := core.WithUser(t.Context(), core.User{ID: "alice"})
		_ = s.store().SetShared(ctx, publicKey(kindBars, "NYSE:KO:15m")+":attempt", M{"slot": publicSlot(s.now())}, publicSnapshotTTL)
		if code, v := signedInRequest(t, mux, target); code != 503 || n(v["retryAfterSeconds"]) != 60 {
			t.Fatal("finished", route, code, v)
		}
	}
}
