package core

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type step struct {
	status int // 0 means a network error
	header http.Header
}

type scripted struct {
	mu    sync.Mutex
	steps []step
	calls int
}

func (s *scripted) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.steps[min(s.calls, len(s.steps)-1)]
	s.calls++
	if st.status == 0 {
		return nil, errors.New("connection reset by peer")
	}
	header := st.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: st.status, Header: header, Body: io.NopCloser(strings.NewReader("body")), Request: r}, nil
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func testUpstream(policy UpstreamPolicy) (*Upstream, *fakeClock, *[]time.Duration) {
	u := NewUpstream(policy)
	clock := &fakeClock{now: time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)}
	waits := &[]time.Duration{}
	u.now = clock.Now
	u.jitter = func(time.Duration) time.Duration { return 0 }
	u.sleep = func(_ context.Context, d time.Duration) error { *waits = append(*waits, d); clock.Add(d); return nil }
	return u, clock, waits
}

func TestUpstreamRetriesOnlyIdempotentTransientFailures(t *testing.T) {
	date := time.Date(2026, 10, 23, 12, 0, 1, 0, time.UTC).Format(http.TimeFormat)
	for _, tc := range []struct {
		name       string
		method     string
		steps      []step
		calls      int
		status     int
		networkErr bool
		waits      []time.Duration
	}{
		{"network error then success", "GET", []step{{}, {status: 200}}, 2, 200, false, []time.Duration{50 * time.Millisecond}},
		{"5xx backs off exponentially", "GET", []step{{status: 503}, {status: 502}, {status: 200}}, 3, 200, false, []time.Duration{50 * time.Millisecond, 100 * time.Millisecond}},
		{"retries are bounded at two", "GET", []step{{status: 500}}, 3, 500, false, []time.Duration{50 * time.Millisecond, 100 * time.Millisecond}},
		{"429 honours Retry-After seconds", "GET", []step{{status: 429, header: http.Header{"Retry-After": {"1"}}}, {status: 200}}, 2, 200, false, []time.Duration{time.Second}},
		{"429 honours Retry-After date", "GET", []step{{status: 429, header: http.Header{"Retry-After": {date}}}, {status: 200}}, 2, 200, false, []time.Duration{time.Second}},
		{"Retry-After beyond the cap returns the answer", "GET", []step{{status: 503, header: http.Header{"Retry-After": {"30"}}}, {status: 200}}, 1, 503, false, nil},
		{"HEAD is idempotent", "HEAD", []step{{status: 503}, {status: 204}}, 2, 204, false, []time.Duration{50 * time.Millisecond}},
		{"404 is never retried", "GET", []step{{status: 404}, {status: 200}}, 1, 404, false, nil},
		{"400 is never retried", "GET", []step{{status: 400}, {status: 200}}, 1, 400, false, nil},
		{"POST 5xx is never retried", "POST", []step{{status: 503}, {status: 200}}, 1, 503, false, nil},
		{"POST network error is never retried", "POST", []step{{}, {status: 200}}, 1, 0, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, _, waits := testUpstream(UpstreamPolicy{MaxRetries: 2, BaseBackoff: 100 * time.Millisecond, MaxBackoff: 2 * time.Second, FailureThreshold: 10, FailureWindow: time.Minute, OpenDuration: time.Minute})
			next := &scripted{steps: tc.steps}
			var body io.Reader
			if tc.method == "POST" {
				body = strings.NewReader("{}")
			}
			req := httptest.NewRequest(tc.method, "https://source.test/data", body)
			resp, err := u.Transport(next, UpstreamCall{}).RoundTrip(req)
			if tc.networkErr != (err != nil) || next.calls != tc.calls || len(*waits) != len(tc.waits) {
				t.Fatal(err, next.calls, *waits)
			}
			for i := range tc.waits {
				if (*waits)[i] != tc.waits[i] {
					t.Fatal(*waits)
				}
			}
			if err == nil {
				if resp.StatusCode != tc.status {
					t.Fatal(resp.StatusCode)
				}
				if b, _ := io.ReadAll(resp.Body); string(b) != "body" {
					t.Fatal("final answer body was consumed")
				}
				_ = resp.Body.Close()
			}
		})
	}
}

func TestRetryAfterParsing(t *testing.T) {
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		wait  time.Duration
		ok    bool
	}{
		{"", 0, false},
		{"3", 3 * time.Second, true},
		{"0", 0, true},
		{"-1", 0, false},
		{"soon", 0, false},
		{"99999999999999", 24 * time.Hour, true},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second, true},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0, true},
	} {
		wait, ok := retryAfter(http.Header{"Retry-After": {tc.value}}, now)
		if wait != tc.wait || ok != tc.ok {
			t.Fatal(tc.value, wait, ok)
		}
	}
}

func TestBackoffHasJitterAndCap(t *testing.T) {
	u := NewUpstream(UpstreamPolicy{MaxRetries: 2, BaseBackoff: time.Second, MaxBackoff: 1500 * time.Millisecond})
	resp := &http.Response{StatusCode: 503, Header: http.Header{}}
	for _, tc := range []struct {
		attempt  int
		low, top time.Duration
	}{{0, 500 * time.Millisecond, time.Second}, {1, 750 * time.Millisecond, 1500 * time.Millisecond}, {4, 750 * time.Millisecond, 1500 * time.Millisecond}} {
		for i := 0; i < 50; i++ {
			wait, ok := u.retryDelay(context.Background(), resp, nil, tc.attempt, true)
			if !ok || wait < tc.low || wait >= tc.top {
				t.Fatal(tc.attempt, wait, ok)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, ok := u.retryDelay(ctx, resp, nil, 0, true); ok {
		t.Fatal("retry scheduled past the call deadline")
	}
}

func TestCircuitBreakerTransitions(t *testing.T) {
	policy := UpstreamPolicy{FailureThreshold: 3, FailureWindow: 10 * time.Second, OpenDuration: 5 * time.Second}
	type action struct {
		advance time.Duration
		status  int // 0 network error, -1 caller cancelled
		fast    bool
	}
	for _, tc := range []struct {
		name    string
		actions []action
	}{
		{"opens after consecutive failures", []action{{0, 500, false}, {0, 0, false}, {0, 503, false}, {0, 200, true}}},
		{"success resets the run", []action{{0, 500, false}, {0, 500, false}, {0, 200, false}, {0, 500, false}, {0, 500, false}, {0, 200, false}}},
		{"failures outside the window do not add up", []action{{0, 500, false}, {0, 500, false}, {11 * time.Second, 500, false}, {0, 500, false}, {0, 200, false}}},
		{"4xx and 429 mean the host answered", []action{{0, 429, false}, {0, 404, false}, {0, 401, false}, {0, 429, false}, {0, 200, false}}},
		{"caller cancellation is not a host failure", []action{{0, -1, false}, {0, -1, false}, {0, -1, false}, {0, 200, false}}},
		{"half-open probe success closes", []action{{0, 500, false}, {0, 500, false}, {0, 500, false}, {4 * time.Second, 200, true}, {time.Second, 200, false}, {0, 500, false}, {0, 200, false}}},
		{"half-open probe failure reopens", []action{{0, 500, false}, {0, 500, false}, {0, 500, false}, {5 * time.Second, 500, false}, {0, 200, true}, {5 * time.Second, 200, false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, clock, _ := testUpstream(policy)
			for i, a := range tc.actions {
				clock.Add(a.advance)
				calls := 0
				next := roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					switch a.status {
					case -1:
						return nil, r.Context().Err()
					case 0:
						return nil, errors.New("dial failed")
					}
					return &http.Response{StatusCode: a.status, Header: http.Header{}, Body: http.NoBody}, nil
				})
				ctx, cancel := context.WithCancel(context.Background())
				if a.status == -1 {
					cancel()
				}
				req := httptest.NewRequest("POST", "https://model.test/v1", strings.NewReader("{}")).WithContext(ctx)
				resp, err := u.Transport(next, UpstreamCall{}).RoundTrip(req)
				cancel()
				var open *CircuitOpenError
				fast := errors.As(err, &open)
				if fast != a.fast || (fast && (calls != 0 || open.Host != "model.test" || !errors.Is(err, ErrCircuitOpen))) {
					t.Fatalf("action %d: fast=%v calls=%d err=%v", i, fast, calls, err)
				}
				if resp != nil {
					_ = resp.Body.Close()
				}
			}
		})
	}
}

func TestHalfOpenAllowsOneProbeAtATime(t *testing.T) {
	u, clock, _ := testUpstream(UpstreamPolicy{FailureThreshold: 1, FailureWindow: time.Minute, OpenDuration: time.Second})
	fail := roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("down") })
	_, _ = u.Transport(fail, UpstreamCall{}).RoundTrip(httptest.NewRequest("GET", "https://h.test/", nil))
	clock.Add(time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	slow := roundTripFunc(func(*http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
	})
	done := make(chan error)
	go func() {
		resp, err := u.Transport(slow, UpstreamCall{}).RoundTrip(httptest.NewRequest("GET", "https://h.test/", nil))
		if err == nil {
			_ = resp.Body.Close()
		}
		done <- err
	}()
	<-entered
	if _, err := u.Transport(slow, UpstreamCall{}).RoundTrip(httptest.NewRequest("GET", "https://h.test/", nil)); !errors.Is(err, ErrCircuitOpen) {
		t.Fatal("second request passed while the probe was in flight", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ok := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
	})
	if resp, err := u.Transport(ok, UpstreamCall{}).RoundTrip(httptest.NewRequest("GET", "https://h.test/", nil)); err != nil {
		t.Fatal("probe success did not close the circuit", err)
	} else {
		_ = resp.Body.Close()
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCallTimeoutBoundsTheWholeExchangeAndCountsAsFailure(t *testing.T) {
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/body" {
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer server.Close()
	defer close(stop)
	for _, tc := range []struct {
		path      string
		parent    bool
		budget    bool
		wantCount int
	}{{"/headers", false, false, 1}, {"/body", false, false, 0}, {"/headers", true, false, 0}, {"/headers", false, true, 0}} {
		u := NewUpstream(UpstreamPolicy{FailureThreshold: 5, FailureWindow: time.Minute, OpenDuration: time.Minute})
		client := u.Client(server.Client(), UpstreamCall{Timeout: 50 * time.Millisecond, CallerBudget: tc.budget})
		ctx := context.Background()
		if tc.parent {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 30*time.Millisecond)
			defer cancel()
			client = u.Client(server.Client(), UpstreamCall{})
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", server.URL+tc.path, strings.NewReader("{}"))
		start := time.Now()
		resp, err := client.Do(req)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
			t.Fatal(tc, err, time.Since(start))
		}
		h := u.host(strings.ToLower(req.URL.Host))
		h.breaker.mu.Lock()
		failures := h.breaker.failures
		h.breaker.mu.Unlock()
		if failures != tc.wantCount {
			t.Fatal(tc, "failures", failures)
		}
	}
}

func TestConcurrencyGateHoldsSlotsUntilBodyClose(t *testing.T) {
	u := NewUpstream(UpstreamPolicy{MaxConcurrent: 1})
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("x"))}, nil
	})
	transport := u.Transport(next, UpstreamCall{})
	first, err := transport.RoundTrip(httptest.NewRequest("GET", "https://busy.test/", nil))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := transport.RoundTrip(httptest.NewRequest("GET", "https://busy.test/", nil).WithContext(ctx)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("gate admitted a second exchange", err)
	}
	if other, err := transport.RoundTrip(httptest.NewRequest("GET", "https://other.test/", nil)); err != nil {
		t.Fatal("gate is not per host", err)
	} else {
		_ = other.Body.Close()
	}
	_ = first.Body.Close()
	_ = first.Body.Close()
	second, err := transport.RoundTrip(httptest.NewRequest("GET", "https://busy.test/", nil))
	if err != nil {
		t.Fatal("closing the body did not release the slot", err)
	}
	_ = second.Body.Close()
	if len(u.host("busy.test").gate) != 0 {
		t.Fatal("double close released twice or leaked a slot")
	}
}

func TestClientKeepsCallerPolicyAndAppSharesState(t *testing.T) {
	redirects := 0
	base := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { redirects++; return nil }, Timeout: time.Minute}
	app := &App{}
	client := app.Upstream().Client(base, UpstreamCall{})
	if client == base || client.Timeout != time.Minute || client.CheckRedirect == nil || base.Transport != nil {
		t.Fatal("client copy changed or dropped the caller's policy")
	}
	if app.Upstream() != app.Upstream() || (&App{}).Upstream() == app.Upstream() {
		t.Fatal("upstream state must be shared within one App only")
	}
}

func TestReadinessReusesUpstreamPolicy(t *testing.T) {
	app := &App{Env: map[string]string{"TV_SERVICE_URL": "http://192.0.2.3:8000"}, KnowledgeReady: func() bool { return true }}
	app.upstream = NewUpstream(UpstreamPolicy{FailureThreshold: 1, FailureWindow: time.Minute, OpenDuration: time.Minute})
	calls := 0
	app.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 2*time.Second {
			t.Error("probe lost its independent 2 s budget")
		}
		return nil, errors.New("feed down")
	})}
	for i := 0; i < 2; i++ {
		code, body := probeReadiness(app, httptest.NewRequest("GET", "/readyz", nil))
		if code != 503 || body["dependencies"].(map[string]string)["tradingview"] != "degraded" {
			t.Fatal(code, body)
		}
	}
	if calls != 1 {
		t.Fatal("open circuit did not short-circuit the second probe", calls)
	}
}
