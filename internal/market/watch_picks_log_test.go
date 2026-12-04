package market

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// watchPickLogs routes slog to a buffer and returns the lines named msg.
func watchPickLogs(t *testing.T) func(msg string) []map[string]any {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func(msg string) []map[string]any {
		lines := []map[string]any{}
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) == nil && entry["msg"] == msg {
				lines = append(lines, entry)
			}
		}
		return lines
	}
}

func builtLine(t *testing.T, lines func(string) []map[string]any) map[string]any {
	t.Helper()
	built := lines("watch_picks_built")
	if len(built) != 1 {
		t.Fatal("watch_picks_built lines", built)
	}
	return built[0]
}

func sumFields(line map[string]any, keys []string) float64 {
	total := 0.0
	for _, key := range keys {
		total += line[key].(float64)
	}
	return total
}

// A key whose plan returns 200 with an empty metric object stores an empty session; the log says the metrics were missing.
func TestWatchPicksLogEmptyMetricsAsMissing(t *testing.T) {
	lines := watchPickLogs(t)
	f := newWatchPickFixture(t)
	for symbol := range f.metrics {
		f.metrics[symbol] = M{}
	}
	f.run()
	if got := f.stored(watchPickDate); got == nil || len(got) != 0 {
		t.Fatal("stored", got)
	}
	line := builtLine(t, lines)
	if line["checked"] != 7.0 || line["metric_missing"] != line["checked"] || line["picks"] != 0.0 || line["technical"] != 7.0 {
		t.Fatal(line)
	}
}

func TestWatchPicksBuiltCountsAddUp(t *testing.T) {
	lines := watchPickLogs(t)
	f := newWatchPickFixture(t)
	pool := watchPickPool()
	// A listed stock with no stored bars.
	for _, symbol := range pool {
		if _, held := f.metrics[symbol]; !held && !strings.Contains(symbol, "-") {
			f.metrics[symbol] = M{"epsTTM": 1.0, "revenueGrowthTTMYoy": 1.0}
			break
		}
	}
	f.rows[watchPickSessionDates(watchPickDate, 1)[0]] = json.RawMessage(`[{"symbol":"AAPL","close":90}]`)
	f.ratings["MSFT"]["period"] = "2026-09-01"
	listed := 0
	for symbol := range f.metrics {
		if slices.Contains(pool, symbol) && symbol != "QQQ" {
			listed++
		}
	}
	f.run()
	if got := f.stored(watchPickDate); !slices.Equal(got, []string{"NVDA"}) {
		t.Fatal(got)
	}
	line := builtLine(t, lines)
	want := map[string]float64{
		"pool": float64(len(pool)), "not_stock": float64(len(pool) - listed), "recent": 1, "no_series": 1, "short_or_stale": 1,
		"failed_uptrend": 1, "failed_down_days": 1, "failed_low": 1, "technical": 6,
		"checked": 6, "metric_missing": 1, "metric_not_positive": 2, "ratings_unusable": 1, "ratings_not_buy": 1, "picks": 1,
	}
	for key, value := range want {
		if line[key] != value {
			t.Fatal(key, line)
		}
	}
	if sumFields(line, watchPickPoolReasons) != line["pool"] || sumFields(line, watchPickFundamentalReasons) != line["checked"] {
		t.Fatal("counts do not add up", line)
	}
}

func TestWatchPicksRunFailureNamesItsCause(t *testing.T) {
	lines := watchPickLogs(t)
	f := newWatchPickFixture(t)
	f.s.app.Client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "supabase.test" && r.Method == http.MethodPost {
			return htmlResponse("unavailable", 503), nil
		}
		return f.roundTrip(r)
	})
	f.run()
	failed := lines("watch_picks_failed")
	if len(failed) != 1 || failed[0]["class"] != "table" {
		t.Fatal("table write", failed)
	}
	if err := f.s.executeWatchPicks(context.Background(), "not-a-date"); watchPickRunClass(err) != "calendar" {
		t.Fatal("calendar", err)
	}
}
