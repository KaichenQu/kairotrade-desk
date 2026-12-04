package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kairotrade/internal/core"
)

// userRequest is signedRequest for a named user, with an optional deadline on the request.
func userRequest(t *testing.T, mux http.Handler, target, user string, deadline time.Duration) (int, M) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	ctx := core.WithUser(r.Context(), core.User{ID: user})
	if deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	mux.ServeHTTP(w, r.WithContext(ctx))
	var v M
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(w.Body.String(), err)
	}
	return w.Code, v
}

func listingQuote(exchangeName string) M {
	quote := quoteValue()
	obj(arr(obj(quote["chart"])["result"])[0])["meta"].(M)["exchangeName"] = exchangeName
	return quote
}

func TestListingAnswersTheListingExchangeOnceADay(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path != "/v8/finance/chart/KO" {
			t.Fatal("unexpected upstream", r.URL.String())
		}
		return jsonResponse(listingQuote("NYQ")), nil
	})
	for range 2 {
		if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 200 || v["exchange"] != "NYSE" || v["symbol"] != "KO" {
			t.Fatal("listing", code, v)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("the cached listing reached upstream again", calls.Load())
	}
}

func TestListingUnknownSymbolFallsBackAndIsHeldBack(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(M{"chart": M{"result": []any{}}}), nil
	})
	for range 2 {
		if code, v := signedRequest(t, mux, "/api/listing?symbol=ZZNONE"); code != 404 || v["exchange"] != nil {
			t.Fatal("unknown listing", code, v)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("an unknown code kept reaching upstream", calls.Load())
	}
}

func TestListingUnmappedExchangeAndBadInput(t *testing.T) {
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(listingQuote("PNK")), nil
	})
	if code, v := signedRequest(t, mux, "/api/listing?symbol=OTCX"); code != 404 || v["exchange"] != nil {
		t.Fatal("unmapped exchange", code, v)
	}
	for _, target := range []string{"/api/listing", "/api/listing?symbol=MES1!", "/api/listing?symbol=ko", "/api/listing?symbol=A&symbol=B"} {
		if code, _ := signedRequest(t, mux, target); code != 400 {
			t.Fatal("bad input accepted", target, code)
		}
	}
}

func TestListingAnswersFromTheQuoteSnapshotWithoutUpstream(t *testing.T) {
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("a tracked symbol reached upstream", r.URL.String())
		return nil, nil
	})
	if err := s.store().Set(context.Background(), publicKey(kindQuote, "KO"), M{"exchange": "NYSE", "price": 70}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 200 || v["exchange"] != "NYSE" {
		t.Fatal("snapshot listing", code, v)
	}
}

func TestListingReadsTheExchangeWithoutAPrice(t *testing.T) {
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(M{"chart": M{"result": []any{M{"meta": M{"exchangeName": "NYQ"}}}}}), nil
	})
	if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 200 || v["exchange"] != "NYSE" {
		t.Fatal("a listed code without a valid price", code, v)
	}
}

func TestListingUpstreamLookupsStayWithinBudget(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(listingQuote("NYQ")), nil
	})
	ask := func(user string, n int) (int, M) {
		return userRequest(t, mux, fmt.Sprintf("/api/listing?symbol=%s%d", user, n), user, 0)
	}
	for n := range 20 {
		if code, _ := ask("A", n); code != 200 {
			t.Fatal("within the user budget", n, code)
		}
	}
	if code, v := ask("A", 20); code != 404 || v["exchange"] != nil || calls.Load() != 20 {
		t.Fatal("over the user budget", code, v, calls.Load())
	}
	for _, user := range []string{"B", "C"} {
		for n := range 20 {
			if code, _ := ask(user, n); code != 200 {
				t.Fatal("within the overall budget", user, n, code)
			}
		}
	}
	if code, _ := ask("D", 0); code != 404 || calls.Load() != 60 {
		t.Fatal("over the overall budget", code, calls.Load())
	}
}

func TestListingFailureLeavesTheQuoteFeedRunning(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return htmlResponse("slow down", http.StatusTooManyRequests), nil
		}
		return jsonResponse(listingQuote("NYQ")), nil
	})
	if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 404 || v["exchange"] != nil {
		t.Fatal("rate-limited listing", code, v)
	}
	if stopped, _ := s.store().Get(context.Background(), ohlcvPrefix+"stopped", nil); stopped {
		t.Fatal("a listing failure stopped the quote feed")
	}
	// The route pauses itself: the next code does not reach upstream.
	if code, _ := signedRequest(t, mux, "/api/listing?symbol=PEP"); code != 404 || calls.Load() != 1 {
		t.Fatal("listing kept calling upstream after a 429", code, calls.Load())
	}
	if _, err := s.fetchQuote(context.Background(), "AAPL"); err != nil || calls.Load() != 2 {
		t.Fatal("the quote feed did not reach upstream after a listing failure", err, calls.Load())
	}
}

func TestListingSlowAnswerIsCachedAfterTheClientGivesUp(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(200 * time.Millisecond):
		}
		return jsonResponse(listingQuote("NYQ")), nil
	})
	userRequest(t, mux, "/api/listing?symbol=KO", "alice", 50*time.Millisecond)
	if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 200 || v["exchange"] != "NYSE" || calls.Load() != 1 {
		t.Fatal("the slow lookup was not cached", code, v, calls.Load())
	}
}

func TestListingOverBudgetMissIsNotHeldBackForOthers(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return jsonResponse(listingQuote("NYQ")), nil
	})
	for n := range 20 {
		if code, _ := userRequest(t, mux, fmt.Sprintf("/api/listing?symbol=A%d", n), "A", 0); code != 200 {
			t.Fatal("within the user budget", n, code)
		}
	}
	if code, _ := userRequest(t, mux, "/api/listing?symbol=KO", "A", 0); code != 404 {
		t.Fatal("over the user budget", code)
	}
	// A's spent budget is A's alone: KO was never looked up, so another user's first ask reaches upstream.
	if code, v := userRequest(t, mux, "/api/listing?symbol=KO", "B", 0); code != 200 || v["exchange"] != "NYSE" || calls.Load() != 21 {
		t.Fatal("another user's lookup was held back by A's budget", code, v, calls.Load())
	}
}

// listingTransport counts every upstream lookup and answers it by the code asked for.
func listingTransport(calls *atomic.Int32, answer func(code string) (*http.Response, error)) roundTripper {
	return func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return answer(strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/"))
	}
}

func TestListingUpstream404LeavesTheRouteRunning(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, listingTransport(&calls, func(code string) (*http.Response, error) {
		if code == "ZZZZ" {
			return htmlResponse("not found", http.StatusNotFound), nil
		}
		return jsonResponse(listingQuote("NYQ")), nil
	}))
	if code, v := signedRequest(t, mux, "/api/listing?symbol=ZZZZ"); code != 404 || v["exchange"] != nil {
		t.Fatal("unknown code", code, v)
	}
	if code, v := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 200 || v["exchange"] != "NYSE" || calls.Load() != 2 {
		t.Fatal("an upstream 404 paused the route", code, v, calls.Load())
	}
	// The unknown code is held back on its own key.
	if code, _ := signedRequest(t, mux, "/api/listing?symbol=ZZZZ"); code != 404 || calls.Load() != 2 {
		t.Fatal("the unknown code reached upstream again", code, calls.Load())
	}
}

func TestListingParallelLookupsStayWithinBudgetAndSlots(t *testing.T) {
	var calls, inFlight, peak atomic.Int32
	_, mux := testService(t, listingTransport(&calls, func(string) (*http.Response, error) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
		return jsonResponse(listingQuote("NYQ")), nil
	}))
	var wg sync.WaitGroup
	for n := range 500 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/listing?symbol=P%d", n), nil)
			mux.ServeHTTP(w, r.WithContext(core.WithUser(r.Context(), core.User{ID: "A"})))
			if w.Code != 200 && w.Code != 404 {
				t.Error("parallel lookup", n, w.Code)
			}
		}()
	}
	wg.Wait()
	if calls.Load() > int32(listingBudget.user) || peak.Load() > 2 {
		t.Fatal("parallel lookups escaped the budget or the slots", calls.Load(), peak.Load())
	}
}

func TestListingPausesOnA429OrThreeFailuresInARow(t *testing.T) {
	var calls atomic.Int32
	_, mux := testService(t, listingTransport(&calls, func(code string) (*http.Response, error) {
		if strings.HasPrefix(code, "T") {
			return nil, context.DeadlineExceeded
		}
		return jsonResponse(listingQuote("NYQ")), nil
	}))
	ask := func(code string) int { status, _ := signedRequest(t, mux, "/api/listing?symbol="+code); return status }
	if ask("T1") != 404 || ask("KO") != 200 || calls.Load() != 2 {
		t.Fatal("one timeout paused the route", calls.Load())
	}
	if ask("T1") != 404 || calls.Load() != 2 {
		t.Fatal("the timed-out code was not held back on its own key", calls.Load())
	}
	for _, code := range []string{"T2", "T3", "T4"} {
		ask(code)
	}
	if ask("PEP") != 404 || calls.Load() != 5 {
		t.Fatal("three timeouts in a row did not pause the route", calls.Load())
	}

	var limited atomic.Int32
	_, mux = testService(t, listingTransport(&limited, func(string) (*http.Response, error) {
		return htmlResponse("slow down", http.StatusTooManyRequests), nil
	}))
	if code, _ := signedRequest(t, mux, "/api/listing?symbol=KO"); code != 404 {
		t.Fatal("rate-limited", code)
	}
	if code, _ := signedRequest(t, mux, "/api/listing?symbol=PEP"); code != 404 || limited.Load() != 1 {
		t.Fatal("one 429 did not pause the route", code, limited.Load())
	}
}

func TestListingPauseHoldsWhenTheCacheLosesIt(t *testing.T) {
	var calls atomic.Int32
	s, mux := testService(t, listingTransport(&calls, func(string) (*http.Response, error) {
		return htmlResponse("slow down", http.StatusTooManyRequests), nil
	}))
	signedRequest(t, mux, "/api/listing?symbol=KO")
	_ = s.app.Cache.Delete(context.Background(), "market:listing:v1:paused")
	if code, _ := signedRequest(t, mux, "/api/listing?symbol=PEP"); code != 404 || calls.Load() != 1 {
		t.Fatal("the pause went with the cache key", code, calls.Load())
	}
}
