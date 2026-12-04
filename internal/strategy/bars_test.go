package strategy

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

	"kairotrade/internal/market"
	"kairotrade/internal/scan"
)

type barTransport func(*http.Request) (*http.Response, error)

func (f barTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestScanBarAdapter(t *testing.T) {
	s, _, _ := serviceFixture(t)
	now := s.now()
	calls := 0
	s.app.Client = &http.Client{Transport: barTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("feed") != "sip" {
			t.Error(r.URL)
		}
		raw, _ := json.Marshal(map[string]any{"bars": map[string][]scan.Bar{"SPY": {{Time: now, Open: 100, High: 101, Low: 99, Close: 100.5, Volume: 20}}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: http.Header{}}, nil
	})}
	source := scanBars{scan.NewData(s.app, nil)}
	out, err := source.Fetch(context.Background(), []string{"SPY"}, now.Add(-time.Hour), now)
	if err != nil || len(out.Bars["SPY"]) != 1 || out.Bars["SPY"][0].Close != 100.5 || calls != 1 {
		t.Fatal(out, err)
	}
	// Cancellation is propagated without a provider call, while unavailable data maps to this package's sentinel.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = source.Fetch(ctx, []string{"SPY"}, now, now); err == nil {
		t.Fatal("cancel ignored")
	}
	s.app.Client = &http.Client{Transport: barTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	source = scanBars{scan.NewData(s.app, nil)}
	if out, err = source.Fetch(context.Background(), []string{"SPY"}, now, now); err != nil || out.Errors["SPY"] == nil {
		t.Fatal(err, out.Errors)
	}
}

func TestRealSourceIsolatesRejectedSymbol(t *testing.T) {
	s, store, _ := serviceFixture(t)
	fixture := loadServiceBars(t)
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		symbols := r.URL.Query().Get("symbols")
		requests = append(requests, symbols)
		if strings.Contains(symbols, "BAD$") {
			w.WriteHeader(400)
			return
		}
		rows := map[string][]scan.Bar{}
		for _, symbol := range strings.Split(symbols, ",") {
			for _, b := range fixture[symbol] {
				rows[symbol] = append(rows[symbol], scan.Bar{Time: b.Time, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": rows})
	}))
	defer server.Close()
	// Redirect only the existing client's HTTP transport; real pagination/pacing/error handling remains active.
	target, _ := url.Parse(server.URL)
	client := server.Client()
	transport := client.Transport
	s.app.Client = &http.Client{Transport: barTransport(func(r *http.Request) (*http.Response, error) {
		copy := r.Clone(r.Context())
		copy.URL.Host = target.Host
		copy.URL.Scheme = target.Scheme
		return transport.RoundTrip(copy)
	})}
	source := scanBars{scan.NewData(s.app, nil)}
	batch, err := source.Fetch(context.Background(), []string{"SPY", "QQQ", "BAD$"}, s.now().AddDate(0, 0, -60), s.now())
	if err != nil || len(batch.Bars["SPY"]) == 0 || len(batch.Bars["QQQ"]) == 0 || batch.Errors["BAD$"] == nil || errors.Is(batch.Errors["BAD$"], ErrUnavailable) || len(requests) != 4 {
		t.Fatal(err, batch.Errors, requests)
	}
	s.source = source
	s.candidates = func(context.Context) ([]string, error) { return []string{"BAD$"}, nil }
	stats, err := s.execute(context.Background())
	if err != nil || stats.Errors != 1 || store.saves != 1 || len(store.signals) == 0 {
		t.Fatal(stats, err)
	}
}

func TestRealSourceOutageAbortsRun(t *testing.T) {
	for _, status := range []int{429, 503, 0} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s, store, _ := serviceFixture(t)
			s.app.Client = &http.Client{Transport: barTransport(func(*http.Request) (*http.Response, error) {
				if status == 0 {
					return nil, errors.New("transport failure")
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{"Retry-After": []string{"0"}}}, nil
			})}
			s.source = scanBars{scan.NewData(s.app, nil)}
			if _, err := s.execute(context.Background()); err == nil || store.saves != 0 || store.rows[0].LastRunAt != nil {
				t.Fatal(err, store.saves)
			}
		})
	}
}

func TestExtendedOpenWindowUsesBoundedProviderRequests(t *testing.T) {
	s, store, _, _ := auditLifecycleFixture(t, 190)
	s.app.Client = &http.Client{Transport: barTransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		start, _ := time.Parse(time.RFC3339, q.Get("start"))
		end, _ := time.Parse(time.RFC3339, q.Get("end"))
		zone, _ := time.LoadLocation("America/New_York")
		rows := map[string][]scan.Bar{}
		for day := start.In(zone); day.Before(end); day = day.AddDate(0, 0, 1) {
			if _, ok := market.EquityClose(day); !ok {
				continue
			}
			at := time.Date(day.Year(), day.Month(), day.Day(), 4, 0, 0, 0, zone)
			for ; at.Hour() < 20; at = at.Add(30 * time.Minute) {
				if at.After(end) {
					break
				}
				for _, symbol := range strings.Split(q.Get("symbols"), ",") {
					rows[symbol] = append(rows[symbol], scan.Bar{Time: at, Open: 100, High: 101, Low: 99, Close: 100, Volume: 1000})
				}
			}
		}
		for symbol, bars := range rows {
			if len(bars) > 5000 {
				t.Errorf("unbounded provider window: %s=%d", symbol, len(bars))
			}
		}
		raw, _ := json.Marshal(map[string]any{"bars": rows})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: http.Header{}}, nil
	})}
	s.source = scanBars{scan.NewData(s.app, nil)}
	if stats, err := s.execute(context.Background()); err != nil || store.saves == 0 {
		t.Fatal(stats, err, store.saves)
	}
}
