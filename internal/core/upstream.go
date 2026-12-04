package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UpstreamPolicy bounds how the service talks to third-party hosts.
type UpstreamPolicy struct {
	// MaxRetries is the number of extra attempts for idempotent requests; it is capped at 2.
	MaxRetries  int
	BaseBackoff time.Duration
	// MaxBackoff is the longest wait between attempts, including a server's Retry-After.
	MaxBackoff time.Duration
	// The circuit opens after FailureThreshold consecutive failures within FailureWindow
	// and stays open for OpenDuration before one half-open probe is let through.
	FailureThreshold int
	FailureWindow    time.Duration
	OpenDuration     time.Duration
	// MaxConcurrent caps in-flight exchanges per host, streams included; zero disables it.
	// A call waits at most GateWait for a slot and then fails with ErrUpstreamSaturated;
	// zero waits as long as the caller's context allows.
	MaxConcurrent int
	GateWait      time.Duration
}

var DefaultUpstreamPolicy = UpstreamPolicy{
	MaxRetries: 2, BaseBackoff: 100 * time.Millisecond, MaxBackoff: 2 * time.Second,
	FailureThreshold: 5, FailureWindow: 30 * time.Second, OpenDuration: 15 * time.Second,
	MaxConcurrent: 64, GateWait: 5 * time.Second,
}

// UpstreamCall is the per-call part of the policy.
type UpstreamCall struct {
	// Timeout bounds the whole exchange, response body included. Zero leaves only the
	// caller's deadline, which streams need because their bodies outlive any fixed budget.
	Timeout time.Duration
	// CallerBudget marks Timeout as the caller's own patience rather than a health limit: a
	// model completion that runs past it is slow, not down, so it does not count toward the
	// circuit.
	CallerBudget bool
	// SkipRateLimitRetry lets a paced caller handle 429 before another request is sent.
	SkipRateLimitRetry bool
}

// Upstream holds the per-host breaker and concurrency state. One instance per App means every
// adopter shares one view of a host, while each call still uses its caller's own client.
type Upstream struct {
	policy UpstreamPolicy
	logger func() *slog.Logger
	now    func() time.Time
	sleep  func(context.Context, time.Duration) error
	jitter func(time.Duration) time.Duration

	mu       sync.Mutex
	hosts    map[string]*upstreamHost
	maxHosts int
}

// maxUpstreamHosts bounds the per-host table. Hosts can be user-influenced (BYOK and Qwen
// workspace subdomains), so idle entries are evicted once the table is full.
const maxUpstreamHosts = 256

type upstreamHost struct {
	name    string
	gate    chan struct{}
	breaker breaker
	users   int // calls in flight, bodies included; guarded by Upstream.mu
}

func NewUpstream(policy UpstreamPolicy) *Upstream {
	policy.MaxRetries = min(max(policy.MaxRetries, 0), 2)
	return &Upstream{
		policy: policy,
		logger: slog.Default,
		now:    time.Now,
		sleep: func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
		jitter: func(d time.Duration) time.Duration {
			if d <= 0 {
				return 0
			}
			return rand.N(d)
		},
		hosts:    map[string]*upstreamHost{},
		maxHosts: maxUpstreamHosts,
	}
}

// Upstream returns the App's shared upstream policy, created on first use.
func (a *App) Upstream() *Upstream {
	a.upstreamOnce.Do(func() {
		if a.upstream == nil {
			a.upstream = NewUpstream(DefaultUpstreamPolicy)
		}
		a.upstream.logger = func() *slog.Logger { return Logger(a) }
	})
	return a.upstream
}

// Client returns a copy of client whose transport applies the policy. The caller's redirect
// rule, jar and timeout are kept and client itself is not modified.
func (u *Upstream) Client(client *http.Client, call UpstreamCall) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	copy.Transport = u.Transport(client.Transport, call)
	return &copy
}

// Transport wraps next (nil means http.DefaultTransport) with the policy.
func (u *Upstream) Transport(next http.RoundTripper, call UpstreamCall) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	// Wrapping twice would take two gate slots per request and deadlock at saturation.
	if wrapped, ok := next.(*upstreamTransport); ok && wrapped.u == u {
		next = wrapped.next
	}
	return &upstreamTransport{u: u, next: next, call: call}
}

func (u *Upstream) host(name string) *upstreamHost {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hostLocked(name)
}

// enter returns the host's entry and pins it until leave, so eviction never drops an entry
// whose gate holds slots or whose probe is in flight.
func (u *Upstream) enter(name string) *upstreamHost {
	u.mu.Lock()
	defer u.mu.Unlock()
	h := u.hostLocked(name)
	h.users++
	return h
}

func (u *Upstream) leave(h *upstreamHost) {
	u.mu.Lock()
	h.users--
	u.mu.Unlock()
}

func (u *Upstream) hostLocked(name string) *upstreamHost {
	h := u.hosts[name]
	if h == nil {
		if len(u.hosts) >= u.maxHosts {
			u.evictLocked()
		}
		h = &upstreamHost{name: name}
		if u.policy.MaxConcurrent > 0 {
			h.gate = make(chan struct{}, u.policy.MaxConcurrent)
		}
		u.hosts[name] = h
	}
	return h
}

// evictLocked drops idle entries, healthy ones first so a failing host keeps its open circuit
// for as long as there is room. Pinned entries are never dropped; if every entry is pinned the
// table grows, which is bounded by the number of calls in flight.
func (u *Upstream) evictLocked() {
	for _, healthyOnly := range []bool{true, false} {
		for name, h := range u.hosts {
			if h.users > 0 || (healthyOnly && !h.breaker.healthy()) {
				continue
			}
			delete(u.hosts, name)
		}
		if len(u.hosts) < u.maxHosts {
			return
		}
	}
}

func (h *upstreamHost) acquire(ctx context.Context, wait time.Duration) error {
	if h.gate == nil {
		return nil
	}
	select {
	case h.gate <- struct{}{}:
		return nil
	default:
	}
	var bound <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		bound = timer.C
	}
	select {
	case h.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-bound:
		return ErrUpstreamSaturated
	}
}

func (h *upstreamHost) release() {
	if h.gate != nil {
		<-h.gate
	}
}

type upstreamTransport struct {
	u    *Upstream
	next http.RoundTripper
	call UpstreamCall
}

func (t *upstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u, caller := t.u, req.Context()
	h := u.enter(strings.ToLower(req.URL.Host))
	ctx, cancel := caller, context.CancelFunc(func() {})
	if t.call.Timeout > 0 {
		ctx, cancel = context.WithTimeout(caller, t.call.Timeout)
	}
	attempts := 1
	if idempotent(req) {
		attempts += u.policy.MaxRetries
	}
	for attempt := 0; ; attempt++ {
		// The circuit is checked before the gate so an open host fails fast even when saturated.
		probe, err := h.breaker.allow(u.now(), u.policy)
		if err != nil {
			cancel()
			u.leave(h)
			return nil, &CircuitOpenError{Host: h.name}
		}
		if err := h.acquire(ctx, u.policy.GateWait); err != nil {
			h.breaker.record(u.now(), ignored, probe, u.policy)
			cancel()
			if errors.Is(err, ErrUpstreamSaturated) {
				u.logger().Warn("upstream_saturated", "upstream_host", h.name, "limit", u.policy.MaxConcurrent)
			}
			u.leave(h)
			return nil, err
		}
		resp, err := t.next.RoundTrip(req.WithContext(ctx))
		wait, retry := u.retryDelay(ctx, resp, err, attempt, attempt+1 < attempts && !(t.call.SkipRateLimitRetry && resp != nil && resp.StatusCode == http.StatusTooManyRequests))
		// A logical call counts once toward the circuit: attempts that will be retried are
		// recorded as ignored, which also hands back a half-open probe for the next attempt.
		result := ignored
		if !retry {
			result = attemptOutcome(caller, ctx, t.call, resp, err)
		}
		if state := h.breaker.record(u.now(), result, probe, u.policy); state != "" {
			u.logger().Warn("upstream_circuit", "upstream_host", h.name, "state", state)
		}
		if !retry {
			if err != nil {
				h.release()
				cancel()
				u.leave(h)
				return nil, err
			}
			resp.Body = &upstreamBody{ReadCloser: resp.Body, done: func() { h.release(); cancel(); u.leave(h) }}
			return resp, nil
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		}
		h.release()
		if err := u.sleep(ctx, wait); err != nil {
			cancel()
			u.leave(h)
			return nil, err
		}
	}
}

// Only bodiless GET and HEAD requests are replayed; a POST may already have taken effect.
func idempotent(req *http.Request) bool {
	return (req.Method == http.MethodGet || req.Method == http.MethodHead || req.Method == "") && (req.Body == nil || req.Body == http.NoBody)
}

// attemptOutcome counts what says the host is unhealthy. A caller that went away (or ran out of
// its own budget) says nothing about the host, and a 4xx (including 429, which is
// per-credential) means it answered.
func attemptOutcome(caller, ctx context.Context, call UpstreamCall, resp *http.Response, err error) outcome {
	switch {
	case err != nil && caller.Err() != nil:
		return ignored
	case err != nil && call.CallerBudget && ctx.Err() != nil:
		return ignored
	case err != nil, resp.StatusCode >= 500:
		return failure
	}
	return success
}

// retryDelay decides whether a failed attempt (0-based) is repeated and how long to wait first.
// A Retry-After longer than MaxBackoff, or a wait that would outlive the deadline, ends the call
// with the last answer instead.
func (u *Upstream) retryDelay(ctx context.Context, resp *http.Response, err error, attempt int, more bool) (time.Duration, bool) {
	if !more || ctx.Err() != nil {
		return 0, false
	}
	if err == nil && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
		return 0, false
	}
	backoff := min(u.policy.BaseBackoff<<attempt, u.policy.MaxBackoff)
	wait := backoff/2 + u.jitter(backoff/2)
	if resp != nil {
		if after, ok := retryAfter(resp.Header, u.now()); ok {
			if after > u.policy.MaxBackoff {
				return 0, false
			}
			wait = max(wait, after)
		}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
		return 0, false
	}
	return wait, true
}

type upstreamBody struct {
	io.ReadCloser
	once sync.Once
	done func()
}

func (b *upstreamBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.done)
	return err
}

// retryAfter reads delta-seconds or an HTTP date; ok is false when the header is absent or invalid.
func retryAfter(header http.Header, now time.Time) (time.Duration, bool) {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		// Clamp before multiplying: a huge value would overflow into a short or negative wait.
		return time.Duration(min(max(seconds, 0), 86400)) * time.Second, seconds >= 0
	}
	at, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(at.Sub(now), 0), true
}

var ErrCircuitOpen = errors.New("upstream circuit open")

// ErrUpstreamSaturated means the host's concurrency gate stayed full for GateWait; the call
// never reached the host and can be reported as temporarily unavailable.
var ErrUpstreamSaturated = errors.New("upstream concurrency limit reached")

// CircuitOpenError is returned without contacting Host while its circuit is open; callers can
// serve a stale snapshot or a degraded response instead of waiting on a failing dependency.
type CircuitOpenError struct{ Host string }

func (e *CircuitOpenError) Error() string { return ErrCircuitOpen.Error() }
func (e *CircuitOpenError) Unwrap() error { return ErrCircuitOpen }
