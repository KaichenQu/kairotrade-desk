package market

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestSignalBarsReadsScheduledStoreAndHonorsFeedPause(t *testing.T) {
	calls := 0
	s, redis, now := dailyFixture(t, func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(M{"bars": []any{seriesBar(time.Now(), 102)}}), nil
	})
	ctx := core.WithUser(context.Background(), core.User{ID: "u"})
	stored := mergeSeries(ohlcvSeries{}, M{"bars": storedFixtureBars(*now, 6)}, 6, *now, false)
	if err := s.store().SetShared(ctx, seriesKey("CME_MINI", "MES1!", "5m"), stored, time.Hour); err != nil {
		t.Fatal(err)
	}
	reads := redis.CommandCount()
	bars, err := s.SignalBars(ctx, "mes1!", "cme_mini", "5m", 360)
	if redis.CommandCount()-reads != 1 {
		t.Fatal("scheduled series should use one store read", redis.CommandCount()-reads)
	}
	if err != nil || len(arr(bars["bars"])) != 6 || bars["fetchedAt"] != stored.UpdatedAt || calls != 0 {
		t.Fatal(bars, err, calls)
	}
	if err = s.store().SetShared(ctx, feedPausedKey, true, time.Hour); err != nil {
		t.Fatal(err)
	}
	_, err = s.SignalBars(ctx, "TEST1!", "CME_MINI", "5m", 360)
	if !errors.Is(err, core.ErrSourceCooldown) || calls != 0 {
		t.Fatal(err, calls)
	}
	_, err = s.SignalBars(context.Background(), "TEST1!", "CME_MINI", "5m", 360)
	if err == nil || calls != 0 {
		t.Fatal(err, calls)
	}
}
