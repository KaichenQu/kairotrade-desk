package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"kairotrade/internal/core"
)

// Failure is the provider-independent reason a model call ended without a result. Streaming
// and non-streaming calls share it, so a caller holding a credit lease can decide what to
// release and what to tell the user from one value.
type Failure int

const (
	FailureNone        Failure = iota
	FailureInvalid             // rejected locally; nothing reached the provider
	FailureCancelled           // the caller went away
	FailureTimeout             // the call budget or the stream idle budget ran out
	FailureRateLimited         // HTTP 429
	FailureRejected            // any other 4xx: credentials, balance, model or request shape
	FailureUnavailable         // 5xx, network failure, open circuit, saturated gate or interrupted stream
	FailureMalformed           // the provider answered outside the protocol
)

var failureNames = [...]string{"none", "invalid", "cancelled", "timeout", "rate_limited", "rejected", "unavailable", "malformed"}

func (f Failure) String() string { return failureNames[f] }

const untrustedEndpointMessage = "Shared mode requires an official HTTPS model address. Choose a supported official provider preset; local and custom hosts require development mode."

var (
	errUntrustedEndpoint = localError(untrustedEndpointMessage)
	// These keep their historical messages: core.LogFailure logs them verbatim as causes.
	errMissingUsage = errors.New("metered stream missing valid usage")
	errInvalidUsage = errors.New("invalid metered usage")
	errStreamFailed = errors.New("upstream model stream failed")
)

// localError is a configuration or argument failure found before any upstream I/O.
type localError string

func (e localError) Error() string { return string(e) }

func Classify(err error) Failure {
	var request *RequestError
	var local localError
	var upstream *UpstreamError
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	switch {
	case err == nil:
		return FailureNone
	case errors.As(err, &request), errors.As(err, &local):
		return FailureInvalid
	case errors.Is(err, context.Canceled):
		return FailureCancelled
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, core.ErrIdleTimeout):
		return FailureTimeout
	case errors.As(err, &upstream):
		switch {
		case upstream.StatusCode == http.StatusTooManyRequests:
			return FailureRateLimited
		case upstream.StatusCode >= 500:
			return FailureUnavailable
		}
		return FailureRejected
	case errors.As(err, &syntax), errors.As(err, &shape), errors.Is(err, errMissingUsage), errors.Is(err, errInvalidUsage):
		return FailureMalformed
	}
	return FailureUnavailable
}

// Retryable allows the one replay a stream gets before its first frame: only a connection that
// broke, never an HTTP answer, a timeout or an open circuit.
func Retryable(err error) bool {
	return Classify(err) == FailureUnavailable && transient(err)
}

func transient(e error) bool {
	s := strings.ToLower(e.Error())
	for _, p := range []string{"terminated", "econnreset", "fetch failed", "socket", "network", "unexpected eof", "connection reset", "broken pipe"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, io.EOF)
}
