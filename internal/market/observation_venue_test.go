package market

import (
	"testing"
	"time"
)

func TestForeignDottedSymbolsDoNotUseUSEquityHours(t *testing.T) {
	now := time.Date(2026, 11, 2, 16, 0, 0, 0, time.UTC)
	for _, symbol := range []string{"7203.T", "VOW.DE", "BHP.AX", "SHOP.TO", "NASDAQ:7203.T"} {
		t.Run(symbol, func(t *testing.T) {
			old := now.AddDate(0, 0, -7)
			if observationStale(symbol, old, now, "5m") || sessionStale(symbol, old, now) {
				t.Fatal("US session applied to foreign dotted symbol", symbol)
			}
		})
	}
}

func TestUSClassSymbolsKeepObservationFreshness(t *testing.T) {
	now := time.Date(2026, 11, 2, 16, 0, 0, 0, time.UTC)
	for _, symbol := range []string{"BRK.A", "BRK.B", "NYSE:BRK.B"} {
		if !observationStale(symbol, now.Add(-2*time.Hour), now, "5m") {
			t.Fatal("US class symbol bypassed observation age", symbol)
		}
		if !sessionStale(symbol, now.AddDate(0, 0, -7), now) {
			t.Fatal("US class symbol bypassed session freshness", symbol)
		}
	}
}
