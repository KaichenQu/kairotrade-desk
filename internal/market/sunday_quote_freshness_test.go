package market

import (
	"context"
	"testing"
	"time"
)

func TestFutureQuoteAgeWaitsForSundaySlot(t *testing.T) {
	for _, tc := range []struct {
		now   string
		stale bool
	}{
		{"2026-11-01T18:30:00-05:00", false},
		{"2026-11-01T18:59:59-05:00", false},
		{"2026-11-01T19:00:00-05:00", true},
		{"2026-07-12T18:30:00-04:00", false},
		{"2026-07-12T19:59:59-04:00", false},
		{"2026-07-12T20:00:00-04:00", true},
	} {
		t.Run(tc.now, func(t *testing.T) {
			s, mux := newFallbackFixture(t)
			now := parseISO(tc.now)
			s.now = func() time.Time { return now }
			local := now.In(marketLocation)
			friday := time.Date(local.Year(), local.Month(), local.Day()-2, 17, 0, 0, 0, marketLocation)
			fetched := time.Date(local.Year(), local.Month(), local.Day(), 7, 5, 0, 0, marketLocation)
			quote := M{"price": 100, "prevClose": 99, "asOf": iso(friday), "fetchedAt": iso(fetched), "slot": publicSlot(fetched)}
			if err := s.store().SetShared(context.Background(), publicKey(kindQuote, "MES=F"), quote, time.Hour); err != nil {
				t.Fatal(err)
			}
			code, value := request(t, mux, "/api/quotes?symbols=MES%3DF")
			if code != 200 || obj(obj(value["quotes"])["MES=F"])["stale"] != tc.stale {
				t.Fatal("Sunday quote age ignored the first scheduled slot", code, value)
			}
		})
	}
}
