package scan

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fixtureProviderError struct{ status int }

func (e fixtureProviderError) Error() string   { return "private provider response" }
func (e fixtureProviderError) StatusCode() int { return e.status }
func TestFinnhubFailuresRetainTheirClass(t *testing.T) {
	for _, tc := range []struct {
		status      int
		class, path string
	}{{429, "rate_limit", "/calendar/earnings"}, {503, "server", "/stock/symbol"}, {200, "decode", "/stock/profile2"}} {
		f := newStoreFixture(t)
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		d := NewData(f.app, func(context.Context, string, url.Values, any) error { return fixtureProviderError{tc.status} })
		d.sleep = func(context.Context, time.Duration) error { return nil }
		_ = d.readFinnhub(context.Background(), tc.path, nil, new(any))
		if !strings.Contains(logs.String(), "scan_data_failed") || !strings.Contains(logs.String(), "class="+tc.class) || !strings.Contains(logs.String(), tc.path) || strings.Contains(logs.String(), "private provider") {
			t.Fatal(tc, logs.String())
		}
	}
}
func TestScanCancelledThenTransportLogsOnlyFailure(t *testing.T) {
	s, f, _ := fixtureService(t)
	var logs bytes.Buffer
	f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = s.store.HasRun(ctx, "2026-11-11", "final")
	transport := f.app.Client.Transport
	f.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("private transport") })
	_, _ = s.store.HasRun(context.Background(), "2026-11-11", "final")
	f.app.Client.Transport = transport
	if strings.Count(logs.String(), "scan_store_failed") != 1 || !strings.Contains(logs.String(), "class=transport") || strings.Contains(logs.String(), "cancelled") || strings.Contains(logs.String(), "private transport") {
		t.Fatal(logs.String())
	}
}

func TestFinnhubReaderPreservesHTTPFailureStatus(t *testing.T) {
	for _, status := range []int{429, 503, 200} {
		f := newStoreFixture(t)
		f.app.Env["FINNHUB_API_KEY"] = "fixture-key"
		f.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("invalid private JSON")), Request: r}, nil
		})
		err := NewFinnhubReader(f.app)(context.Background(), "/calendar/earnings", url.Values{}, new(any))
		var provider interface{ StatusCode() int }
		if !errors.As(err, &provider) || provider.StatusCode() != status || strings.Contains(err.Error(), "private") {
			t.Fatal(status, err)
		}
	}
}

func TestFinnhubHTTPFailuresReachDataLog(t *testing.T) {
	for _, status := range []int{429, 503} {
		f := newStoreFixture(t)
		f.app.Env["FINNHUB_API_KEY"] = "fixture-key"
		var logs bytes.Buffer
		f.app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
		f.app.Client.Transport = scanTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("private response")), Request: r}, nil
		})
		d := NewData(f.app, NewFinnhubReader(f.app))
		d.sleep = func(context.Context, time.Duration) error { return nil }
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := d.readFinnhub(ctx, "/calendar/earnings", url.Values{}, new(any))
		cancel()
		class := "server"
		if status == 429 {
			class = "rate_limit"
		}
		if err == nil || !strings.Contains(logs.String(), "scan_data_failed") || !strings.Contains(logs.String(), "class="+class) || strings.Contains(logs.String(), "private response") {
			t.Fatal(status, err, logs.String())
		}
	}
}
