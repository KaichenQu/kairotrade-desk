package market

import (
	"context"
	"slices"
	"testing"
)

func TestSectorLeadersCoverEverySectorAndSchedule(t *testing.T) {
	if len(sectorLeaders) != len(sectors) {
		t.Fatalf("leaders for %d sectors, want %d", len(sectorLeaders), len(sectors))
	}
	seen := map[string]string{}
	for _, sector := range sectors {
		leaders := sectorLeaders[sector.id]
		if len(leaders) == 0 {
			t.Fatal("no leaders for", sector.id)
		}
		for _, leader := range leaders {
			if !symbolRE.MatchString(leader[0]) || leader[1] == "" {
				t.Fatal("invalid leader", sector.id, leader)
			}
			if other, dup := seen[leader[0]]; dup {
				t.Fatal("leader listed twice", leader[0], other, sector.id)
			}
			seen[leader[0]] = sector.id
		}
	}
	s, _ := testService(t, nil)
	ctx := context.Background()
	quotes, sparks := s.quoteIDs(ctx), s.intradaySparkIDs(ctx)
	for symbol := range seen {
		if ticker := toYahoo(symbol); !slices.Contains(quotes, ticker) || !slices.Contains(sparks, ticker+":1d") {
			t.Fatal("leader not scheduled", symbol, ticker)
		}
	}
	if !slices.Contains(quotes, "BRK-B") || slices.Contains(quotes, "BRK.B") {
		t.Fatal("class shares must be scheduled in Yahoo spelling", quotes)
	}
}
