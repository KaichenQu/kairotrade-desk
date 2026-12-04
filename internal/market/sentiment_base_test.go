package market

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSentimentSectorSync(t *testing.T) {
	data, err := os.ReadFile("../../web/src/lib/sectors.ts")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`'([^']+)': '([^']+)'`).FindAllStringSubmatch(string(data), -1)
	if len(rows) != len(sentimentSectors) {
		t.Fatal("sector count drift", len(rows), len(sentimentSectors))
	}
	for i, row := range rows {
		tickers := []string{}
		for _, id := range strings.Split(row[2], ",") {
			_, ticker, _ := strings.Cut(id, ":")
			tickers = append(tickers, ticker)
		}
		if row[1] != sentimentSectors[i].name || !slices.Equal(tickers, sentimentSectors[i].tickers) {
			t.Fatal("sector drift", row[1])
		}
	}
}

func TestSentimentBaseStoredDollarVolume(t *testing.T) {
	s, _, _ := dailyFixture(t, func(_ *http.Request) (*http.Response, error) { t.Fatal("base reached upstream"); return nil, nil })
	ctx := t.Context()
	now := time.Now().UTC().Add(-time.Hour).Unix()
	// The oldest outlier is excluded; close times volume, rather than either alone, wins.
	for ticker, series := range map[string]ohlcvSeries{
		"NVDA": {T: []int64{now - 5*86400, now - 4*86400, now - 3*86400, now - 2*86400, now - 86400, now}, O: make([]float64, 6), H: make([]float64, 6), L: make([]float64, 6), C: []float64{99999, 2, 2, 2, 2, 2}, V: []float64{99999, 3, 3, 3, 3, 3}},
		"AMD":  {T: []int64{now}, O: []float64{1}, H: []float64{1}, L: []float64{1}, C: []float64{3}, V: []float64{3}},
		"AAPL": {T: []int64{now}, O: []float64{1}, H: []float64{1}, L: []float64{1}, C: []float64{1}, V: []float64{9}},
	} {
		if err := s.store().SetShared(ctx, dailyKey(ticker), series, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	got, err := SentimentBase(ctx, s.app.Cache)
	if err != nil || len(got) != 28 {
		t.Fatal(got, err)
	}
	if !slices.Equal(got[:3], []string{"AAPL", "AMD", "NVDA"}) {
		t.Fatal("rank/tie/missing", got[:10])
	}
	if !slices.IsSorted(got[3:10]) {
		t.Fatal("missing order", got[:10])
	}
	offset := 10
	for _, group := range sentimentSectors[5:] {
		want := slices.Clone(group.tickers)
		slices.Sort(want)
		if !slices.Equal(got[offset:offset+3], want[:3]) {
			t.Fatal(group.name, got[offset:offset+3])
		}
		offset += 3
	}
}

func TestSentimentBaseRecentNonzeroAndCorrupt(t *testing.T) {
	s, _, _ := dailyFixture(t, func(*http.Request) (*http.Response, error) { t.Fatal("upstream"); return nil, nil })
	ctx := t.Context()
	now := time.Now()
	for ticker, series := range map[string]ohlcvSeries{
		"NVDA": {T: []int64{now.Add(-11 * 24 * time.Hour).Unix()}, C: []float64{99999}, V: []float64{99999}},
		"AAPL": {T: []int64{now.Unix()}, C: []float64{999}, V: []float64{0}},
		"AMD":  {T: []int64{now.Unix()}, C: []float64{1}, V: []float64{1}},
		"AAOI": {T: []int64{now.Unix()}, C: []float64{1, 999}, V: []float64{999}},
		"ADBE": {T: []int64{now.Unix()}, C: []float64{999}, V: []float64{1, 999}},
	} {
		s.store().SetShared(ctx, dailyKey(ticker), series, time.Hour)
	}
	got, err := SentimentBase(ctx, s.app.Cache)
	if err != nil || got[0] != "AMD" || !slices.IsSorted(got[1:10]) {
		t.Fatal(got, err)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	s.store().SetShared(ctx, dailyKey("AMZN"), map[string]any{"c": "corrupt"}, time.Hour)
	got, err = SentimentBase(ctx, s.app.Cache)
	if err != nil || got[0] != "AMD" {
		t.Fatal("one corrupt series failed base", got, err)
	}
	if strings.Count(logs.String(), "sentiment_daily_invalid") != 1 {
		t.Fatal("corrupt series must log once", logs.String())
	}
}
