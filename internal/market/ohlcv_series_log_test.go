package market

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

// seriesPassLog runs one pass whose feed calls each take delay on the fake clock and returns its ohlcv_series_pass line.
func seriesPassLog(t *testing.T, ctx context.Context, delay time.Duration, only ...string) map[string]any {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var now *time.Time
	s, _, clock := dailyFixture(t, func(r *http.Request) (*http.Response, error) {
		*now = now.Add(delay)
		return jsonResponse(M{"bars": []any{seriesBar(now.Truncate(5*time.Minute), 102)}}), nil
	})
	now = clock
	*now = time.Date(2026, 10, 26, 12, 20, 0, 0, marketLocation)
	s.app.Env["TV_SERVICE_URL"] = "http://sidecar.test"
	s.syncSeriesOHLCV(ctx, only...)
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil && entry["msg"] == "ohlcv_series_pass" {
			return entry
		}
	}
	t.Fatal("no ohlcv_series_pass line", logs.String())
	return nil
}

func TestSeriesPassLogsFeedLatencyAndStopReason(t *testing.T) {
	done := seriesPassLog(t, context.Background(), 2*time.Second, "CME_MINI:MES1!:5m", "CME_MINI:MES1!:15m")
	if done["stop"] != "none" || done["fetched"] != 2.0 {
		t.Fatal("completed pass", done)
	}
	if maxMs, sumMs := done["feed_max_ms"].(float64), done["feed_sum_ms"].(float64); maxMs < 2000 || sumMs < 4000 || maxMs > sumMs {
		t.Fatal("latency", done)
	}
	// 40 s for the first call leaves less than feedCallBudget of the 60 s pass for the second.
	stopped := seriesPassLog(t, context.Background(), 40*time.Second, "CME_MINI:MES1!:5m", "CME_MINI:MES1!:15m")
	if stopped["stop"] != "budget" || stopped["fetched"] != 1.0 || stopped["skipped_budget"] != 1.0 || stopped["feed_max_ms"] != stopped["feed_sum_ms"] {
		t.Fatal("budget pass", stopped)
	}
	// requestFits also refuses a cancelled context; that pass is cancelled, not out of budget.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if budgetStop(cancelled) != "cancelled" || budgetStop(context.Background()) != "budget" {
		t.Fatal("budget stop reason", budgetStop(cancelled), budgetStop(context.Background()))
	}
}
