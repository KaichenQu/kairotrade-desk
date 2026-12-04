package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func ok200(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
}

func TestStalledHalfOpenProbeIsAbandonedAfterOpenDuration(t *testing.T) {
	u, clock, _ := testUpstream(UpstreamPolicy{FailureThreshold: 1, FailureWindow: time.Minute, OpenDuration: time.Second})
	_, _ = u.Transport(roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("down") }), UpstreamCall{}).
		RoundTrip(httptest.NewRequest("POST", "https://h.test/", strings.NewReader("{}")))
	clock.Add(time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	stalled := make(chan error, 1)
	go func() {
		_, err := u.Transport(roundTripFunc(func(*http.Request) (*http.Response, error) {
			close(entered)
			<-release
			return nil, errors.New("headers never came")
		}), UpstreamCall{}).RoundTrip(httptest.NewRequest("POST", "https://h.test/", strings.NewReader("{}")))
		stalled <- err
	}()
	<-entered
	for _, tc := range []struct {
		advance time.Duration
		fast    bool
	}{{0, true}, {time.Second, true}, {time.Millisecond, false}} {
		clock.Add(tc.advance)
		resp, err := u.Transport(roundTripFunc(ok200), UpstreamCall{}).RoundTrip(httptest.NewRequest("POST", "https://h.test/", strings.NewReader("{}")))
		if errors.Is(err, ErrCircuitOpen) != tc.fast {
			t.Fatal(tc, err)
		}
		if err == nil {
			_ = resp.Body.Close()
		}
	}
	close(release)
	<-stalled
	// The abandoned probe's late failure must not reopen the circuit the fresh probe closed.
	resp, err := u.Transport(roundTripFunc(ok200), UpstreamCall{}).RoundTrip(httptest.NewRequest("POST", "https://h.test/", strings.NewReader("{}")))
	if err != nil {
		t.Fatal("stale probe result reopened the circuit", err)
	}
	_ = resp.Body.Close()
}

func TestGateWaitIsBoundedTypedAndLogged(t *testing.T) {
	for _, tc := range []struct {
		name      string
		gateWait  time.Duration
		ctxWait   time.Duration
		saturated bool
	}{
		{"bound expires first", 20 * time.Millisecond, time.Second, true},
		{"caller gives up first", time.Second, 20 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs lockedBuffer
			u := NewUpstream(UpstreamPolicy{MaxConcurrent: 1, GateWait: tc.gateWait})
			u.logger = func() *slog.Logger { return slog.New(slog.NewJSONHandler(&logs, nil)) }
			transport := u.Transport(roundTripFunc(ok200), UpstreamCall{})
			held, err := transport.RoundTrip(httptest.NewRequest("GET", "https://api.deepseek.com/", nil))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Body.Close()
			ctx, cancel := context.WithTimeout(context.Background(), tc.ctxWait)
			defer cancel()
			start := time.Now()
			_, err = transport.RoundTrip(httptest.NewRequest("GET", "https://api.deepseek.com/", nil).WithContext(ctx))
			if errors.Is(err, ErrUpstreamSaturated) != tc.saturated || (!tc.saturated && !errors.Is(err, context.DeadlineExceeded)) || time.Since(start) > 500*time.Millisecond {
				t.Fatal(err, time.Since(start))
			}
			logged := strings.Count(logs.String(), `"upstream_saturated"`)
			if (logged == 1) != tc.saturated || (tc.saturated && !strings.Contains(logs.String(), `"upstream_host":"api.deepseek.com"`)) {
				t.Fatal(logs.String())
			}
			if len(u.host("api.deepseek.com").gate) != 1 {
				t.Fatal("rejected call took a slot")
			}
		})
	}
}

func TestRetriedCallCountsOnceTowardCircuit(t *testing.T) {
	u, clock, _ := testUpstream(UpstreamPolicy{MaxRetries: 2, BaseBackoff: time.Millisecond, MaxBackoff: time.Second, FailureThreshold: 2, FailureWindow: time.Minute, OpenDuration: time.Second})
	failing := &scripted{steps: []step{{status: 503}}}
	get := func(next http.RoundTripper) error {
		resp, err := u.Transport(next, UpstreamCall{}).RoundTrip(httptest.NewRequest("GET", "https://feed.test/health", nil))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get(failing); err != nil || failing.calls != 3 {
		t.Fatal(err, failing.calls)
	}
	if h := u.host("feed.test"); h.breaker.state != circuitClosed || h.breaker.failures != 1 {
		t.Fatal("three attempts of one call counted", h.breaker.failures)
	}
	_ = get(failing)
	if err := get(failing); !errors.Is(err, ErrCircuitOpen) {
		t.Fatal("second failed call did not open the circuit", err)
	}
	// A half-open probe that is retried keeps the probe across its own attempts.
	clock.Add(time.Second)
	recovering := &scripted{steps: []step{{status: 503}, {status: 200}}}
	if err := get(recovering); err != nil || recovering.calls != 2 || u.host("feed.test").breaker.state != circuitClosed {
		t.Fatal(err, recovering.calls)
	}
}

func TestWrappingTwiceTakesOneGateSlot(t *testing.T) {
	u := NewUpstream(UpstreamPolicy{MaxConcurrent: 1, GateWait: 20 * time.Millisecond})
	inner := u.Client(&http.Client{Transport: roundTripFunc(ok200)}, UpstreamCall{})
	outer := u.Client(inner, UpstreamCall{Timeout: time.Second})
	resp, err := outer.Get("https://twice.test/")
	if err != nil {
		t.Fatal("double wrap needed two slots", err)
	}
	_ = resp.Body.Close()
}
