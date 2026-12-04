package scan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStrategyBarsUseDelayedSIPHistoryAndPagination(t *testing.T) {
	d, _ := dataFixture(t, false)
	d.pace = func(context.Context) error { return nil }
	now := d.now()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if q.Get("end") != now.Add(-DelayedCutoff).UTC().Format(time.RFC3339) {
			t.Error("historical SIP must be delayed", q)
		}
		if q.Get("feed") != "sip" || q.Get("timeframe") != "30Min" || q.Get("symbols") != "QQQ,SPY" || q.Get("adjustment") != "split" {
			t.Error(q)
		}
		bars := map[string][]Bar{}
		next := ""
		if calls == 1 {
			bars["QQQ"] = make([]Bar, 1000)
			next = "page-2"
		} else {
			if q.Get("page_token") != "page-2" {
				t.Error(q)
			}
			bars["QQQ"] = make([]Bar, 20)
			bars["SPY"] = make([]Bar, 13)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"bars": bars, "next_page_token": next})
	}))
	defer server.Close()
	d.dataURL = server.URL
	lengths := map[string]int{}
	err := d.WalkStrategyBars(context.Background(), []string{"QQQ", "SPY"}, now.AddDate(0, 0, -60), now, func(symbol string, bars []Bar) error { lengths[symbol] = len(bars); return nil })
	if err != nil || calls != 2 || lengths["QQQ"] != 1020 || lengths["SPY"] != 13 {
		t.Fatal(err, calls, lengths)
	}
}
