package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type scanTransport func(*http.Request) (*http.Response, error)

func (f scanTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTransientRetriesAndSharedCooldown(t *testing.T) {
	d, _ := dataFixture(t, false)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch calls {
		case 1:
			w.WriteHeader(503)
		case 2:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
		default:
			fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	defer server.Close()
	delays := []time.Duration{}
	d.sleep = func(ctx context.Context, d time.Duration) error { delays = append(delays, d); return nil }
	started := time.Now()
	var reply map[string]any
	if status, err := d.get(context.Background(), server.URL, "/fixture", nil, &reply); err != nil || status != 200 || calls != 3 || reply["ok"] != true {
		t.Fatal(status, err, calls, reply)
	}
	if len(delays) != 2 || delays[0] != RetryBackoff || delays[1] != 2*RetryBackoff || time.Since(started) < 2*AlpacaRequestPace-25*time.Millisecond {
		t.Fatal(delays, time.Since(started))
	}
}
func TestRetryBoundsAndPermanentErrors(t *testing.T) {
	for _, status := range []int{403, 503, 200} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.pace = func(context.Context) error { return nil }
			d.sleep = func(context.Context, time.Duration) error { return nil }
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(status)
				fmt.Fprint(w, "malformed")
			}))
			defer server.Close()
			var reply map[string]any
			got, err := d.get(context.Background(), server.URL, "/fixture", nil, &reply)
			want := 1
			if status == 503 {
				want = ProviderAttempts
			}
			if got != status || err == nil || calls != want {
				t.Fatal(got, err, calls)
			}
		})
	}
	d, _ := dataFixture(t, false)
	d.pace = func(ctx context.Context) error { return ctx.Err() }
	d.sleep = func(context.Context, time.Duration) error { return nil }
	calls := 0
	d.app.Client = &http.Client{Transport: scanTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if calls < 3 {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}}, nil
	})}
	var reply map[string]any
	if _, err := d.get(context.Background(), "https://fixture.invalid", "/fixture", nil, &reply); err != nil || calls != 3 {
		t.Fatal(err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.get(ctx, "https://fixture.invalid", "/fixture", nil, &reply); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.sleep = func(context.Context, time.Duration) error { return context.Canceled }
	calls = 0
	if _, err := d.get(context.Background(), "https://fixture.invalid", "/fixture", nil, &reply); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}
func TestMarketCapMissingAndProviderFailureAreDifferent(t *testing.T) {
	d, _ := dataFixture(t, false)
	original := d.finnhub
	calls := 0
	d.sleep = func(context.Context, time.Duration) error { return nil }
	d.finnhub = func(ctx context.Context, path string, q url.Values, out any) error {
		if path == "/stock/profile2" {
			calls++
			if calls < 3 {
				return ErrUnavailable
			}
		}
		return original(ctx, path, q, out)
	}
	if cap, err := d.marketCap(context.Background(), "TTEK"); err != nil || cap == nil || *cap != 4e8 || calls != 3 {
		t.Fatal(cap, err, calls)
	}
	d.app.Cache.Delete(context.Background(), d.marketCapKey("TTEK"))
	d.finnhub = func(_ context.Context, _ string, _ url.Values, out any) error {
		return json.Unmarshal([]byte(`{}`), out)
	}
	if cap, err := d.marketCap(context.Background(), "TTEK"); err != nil || cap != nil {
		t.Fatal("genuinely absent cap", cap, err)
	}
	d.app.Cache.Delete(context.Background(), d.marketCapKey("TTEK"))
	d.finnhub = func(ctx context.Context, path string, q url.Values, out any) error {
		if path == "/stock/profile2" {
			return ErrUnavailable
		}
		return original(ctx, path, q, out)
	}
	if _, err := d.Compute(context.Background(), d.now()); err == nil {
		t.Fatal("provider failure silently dropped candidates")
	}
}
func TestPaginationPageCapAndValidation(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.pace = func(context.Context) error { return nil }
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{}, "next_page_token": fmt.Sprint(calls)})
	}))
	defer server.Close()
	d.dataURL = server.URL
	if _, err := d.bars(context.Background(), "TTEK", d.now(), d.now(), "1Day"); err == nil || calls != MaxBarsPages {
		t.Fatal(err, calls)
	}
	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{"UNREQUESTED": []Bar{{}}}})
	}))
	defer server2.Close()
	d.dataURL = server2.URL
	if _, err := d.bars(context.Background(), "TTEK", d.now(), d.now(), "1Day"); err == nil {
		t.Fatal("unexpected symbol")
	}
}

func TestBarStreamingGuardsAndCallbackFailure(t *testing.T) {
	for _, mode := range []string{"too-many", "backwards", "callback"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := dataFixture(t, false)
			d.pace = func(context.Context) error { return nil }
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				rows := []Bar{{Time: d.now()}}
				symbol, next := "B", ""
				if mode == "too-many" {
					rows = make([]Bar, MaxSymbolBars+1)
				}
				if mode == "backwards" {
					if calls == 1 {
						next = "page2"
					} else {
						symbol = "A"
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"bars": map[string]any{symbol: rows}, "next_page_token": next})
			}))
			defer server.Close()
			d.dataURL = server.URL
			if err := d.walkBars(context.Background(), []string{"A", "B"}, d.now(), d.now(), "1Day", func(string, []Bar) error {
				if mode == "callback" {
					return ErrUnavailable
				}
				return nil
			}); err == nil {
				t.Fatal(mode)
			}
		})
	}
}
func TestHTTPAndFinnhubTrustBoundaries(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.pace = func(context.Context) error { return nil }
	d.sleep = func(context.Context, time.Duration) error { return nil }
	var out map[string]any
	if _, err := d.get(context.Background(), "://bad", "/fixture", nil, &out); err == nil {
		t.Fatal("bad URL")
	}
	d.pace = func(context.Context) error { return ErrUnavailable }
	if _, err := d.get(context.Background(), "https://fixture.invalid", "/fixture", nil, &out); err == nil {
		t.Fatal("gate failure")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.readFinnhub(ctx, "/fixture", nil, &out); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.finnhub = func(context.Context, string, url.Values, any) error { return ErrUnavailable }
	d.sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if err := d.readFinnhub(context.Background(), "/fixture", nil, &out); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
