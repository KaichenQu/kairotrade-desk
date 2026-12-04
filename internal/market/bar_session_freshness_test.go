package market

import (
	"context"
	"testing"
	"time"
)

func TestRegisteredBarsUseSessionFreshness(t *testing.T) {
	for _, tc := range []struct {
		interval string
		day      int
		stale    bool
	}{
		{"5m", 30, false}, {"1d", 30, false}, {"5m", 29, true}, {"1d", 29, true},
	} {
		t.Run(tc.interval+"/"+time.Date(2026, 10, tc.day, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), func(t *testing.T) {
			s, mux := newFallbackFixture(t)
			now := time.Date(2026, 11, 2, 16, 0, 0, 0, time.UTC)
			s.now = func() time.Time { return now }
			at := time.Date(2026, 10, tc.day, 20, 0, 0, 0, time.UTC)
			fetched := time.Date(2026, 11, 2, 12, 5, 0, 0, time.UTC)
			snapshot := M{"bars": []any{seriesBar(at, 100)}, "source": "TradingView", "asOf": iso(at), "fetchedAt": iso(fetched), "slot": publicSlot(fetched)}
			if err := s.store().SetShared(context.Background(), publicKey(kindBars, "NASDAQ:ZZTEST:"+tc.interval), snapshot, time.Hour); err != nil {
				t.Fatal(err)
			}
			code, value := request(t, mux, "/api/bars?symbol=ZZTEST&exchange=NASDAQ&interval="+tc.interval+"&nBars=1")
			if code != 200 || value["stale"] != tc.stale {
				t.Fatal("registered bar freshness ignored its session", code, value)
			}
		})
	}
}
