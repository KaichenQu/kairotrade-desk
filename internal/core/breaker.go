package core

import (
	"sync"
	"time"
)

type outcome int

const (
	success outcome = iota
	failure
	ignored
)

type circuitState int

const (
	circuitClosed circuitState = iota
	circuitOpen
	circuitHalfOpen
)

// breaker is one host's circuit: closed → open after consecutive failures inside a window,
// open → half-open after a cool-down, half-open → closed on the single probe's success.
type breaker struct {
	mu           sync.Mutex
	state        circuitState
	failures     int
	streak       time.Time // first failure of the current run
	until        time.Time // end of the open period
	probe        uint64    // token of the probe in flight; 0 when none
	probeStarted time.Time
	tokens       uint64
}

// allow reports whether an attempt may start now. A non-zero probe token marks the half-open
// trial whose result decides the circuit. A probe that has not answered within OpenDuration
// (a stream waiting minutes for headers) is abandoned so recovery is not held hostage by it.
func (b *breaker) allow(now time.Time, policy UpstreamPolicy) (probe uint64, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == circuitOpen {
		if now.Before(b.until) {
			return 0, ErrCircuitOpen
		}
		b.state = circuitHalfOpen
	}
	if b.state == circuitHalfOpen {
		if b.probe != 0 && now.Sub(b.probeStarted) <= policy.OpenDuration {
			return 0, ErrCircuitOpen
		}
		b.tokens++
		b.probe, b.probeStarted = b.tokens, now
		return b.probe, nil
	}
	return 0, nil
}

// healthy reports a closed circuit with no failures pending: dropping it loses nothing.
func (b *breaker) healthy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state == circuitClosed && b.failures == 0 && b.probe == 0
}

// record applies one attempt's outcome and returns "open" or "closed" when the circuit changes.
func (b *breaker) record(now time.Time, result outcome, probe uint64, policy UpstreamPolicy) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	// An abandoned probe answering late says nothing about the host now, whatever the state.
	if probe != 0 && probe != b.probe {
		return ""
	}
	if b.state != circuitClosed {
		// Only the current probe decides; attempts that started before the circuit opened
		// say nothing about recovery.
		if probe == 0 {
			return ""
		}
		b.probe = 0
		switch result {
		case success:
			b.state, b.failures = circuitClosed, 0
			return "closed"
		case failure:
			b.state, b.until = circuitOpen, now.Add(policy.OpenDuration)
			return "open"
		}
		return ""
	}
	switch result {
	case success:
		b.failures = 0
	case failure:
		if b.failures == 0 || now.Sub(b.streak) > policy.FailureWindow {
			b.failures, b.streak = 0, now
		}
		b.failures++
		if policy.FailureThreshold > 0 && b.failures >= policy.FailureThreshold {
			b.state, b.until, b.failures = circuitOpen, now.Add(policy.OpenDuration), 0
			return "open"
		}
	}
	return ""
}
