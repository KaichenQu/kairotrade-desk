package market

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTwelveHourQuotesRemainFreshMondayAtEleven(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 16, 0, 0, 0, time.UTC) // Monday 11:00 ET
	fetched := time.Date(2026, 11, 2, 12, 5, 0, 0, time.UTC)
	friday := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for _, ticker := range tileQuoteUniverse {
		observed := friday
		if strings.HasSuffix(ticker, "=F") {
			observed = fetched
		}
		quote := M{"price": 100, "prevClose": 99, "asOf": iso(observed), "fetchedAt": iso(fetched), "slot": publicSlot(fetched)}
		if err := s.store().SetShared(context.Background(), publicKey(kindQuote, ticker), quote, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	stale := 0
	for start := 0; start < len(tileQuoteUniverse); start += 50 {
		tickers := tileQuoteUniverse[start:min(start+50, len(tileQuoteUniverse))]
		code, value := request(t, mux, "/api/quotes?symbols="+url.QueryEscape(strings.Join(tickers, ",")))
		if code != 200 || len(obj(value["quotes"])) != len(tickers) {
			t.Fatal(code, value)
		}
		for _, quote := range obj(value["quotes"]) {
			if obj(quote)["stale"] == true {
				stale++
			}
		}
	}
	if stale != 0 {
		t.Fatalf("cadence alone marked %d/%d tiles stale at Monday 11:00 ET", stale, len(tileQuoteUniverse))
	}
}

func TestTwelveHourQuotesStillRejectOlderSessions(t *testing.T) {
	s, mux := newFallbackFixture(t)
	now := time.Date(2026, 11, 2, 16, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	for _, tc := range []struct {
		ticker string
		at     time.Time
	}{
		{"XLE", time.Date(2026, 10, 29, 20, 0, 0, 0, time.UTC)},
		{"MES=F", now.Add(-25 * time.Hour)},
	} {
		quote := M{"price": 100, "prevClose": 99, "asOf": iso(tc.at), "fetchedAt": iso(now), "slot": publicSlot(now)}
		if err := s.store().SetShared(context.Background(), publicKey(kindQuote, tc.ticker), quote, time.Hour); err != nil {
			t.Fatal(err)
		}
		code, value := request(t, mux, "/api/quotes?symbols="+url.QueryEscape(tc.ticker))
		if code != 200 || obj(obj(value["quotes"])[tc.ticker])["stale"] != true {
			t.Fatal("older session quote appeared fresh", tc.ticker, code, value)
		}
	}
}
