package market

import "testing"

func TestYahooTicker(t *testing.T) {
	for _, tc := range []struct{ exchange, symbol, want string }{
		{"NYSE", "BRK.B", "BRK-B"},
		{"US", "BRK.B", "BRK-B"},
		{"NASDAQ", "BRK.B", "BRK-B"},
		{"AMEX", "BRK.B", "BRK-B"},
		{"LSE", "VOD.L", "VOD.L"},
		{"FWB", "BMW.F", "BMW.F"},
		{"TSXV", "XYZ.V", "XYZ.V"},
		{"", "LSE:VOD.L", "VOD.L"},
		{"", "NYSE:BRK.B", "BRK-B"},
		{"", "BRK.B", "BRK-B"},
		{"HKEX", "0700.HK", "0700.HK"},
		{"SSE", "600519.SS", "600519.SS"},
		{"SZSE", "000001.SZ", "000001.SZ"},
		{"SSE", "600519", "600519.SS"},
		{"SZSE", "000001", "000001.SZ"},
		{"", "SSE:600519", "600519.SS"},
		{"", "SZSE:000001", "000001.SZ"},
		{"NASDAQ", "AAPL", "AAPL"},
		{"", "ABC.DE", "ABC.DE"},
	} {
		if got := YahooTicker(tc.exchange, tc.symbol); got != tc.want {
			t.Errorf("%s:%s: got %s want %s", tc.exchange, tc.symbol, got, tc.want)
		}
	}
}
