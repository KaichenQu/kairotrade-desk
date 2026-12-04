package ai

import (
	"context"
	"errors"
	"strings"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

// loadDailyQuote prefers the stored daily bars and intraday spark; only missing data uses the guarded fallback.
func (s *Service) loadDailyQuote(ctx context.Context, ticker string) (core.CacheResult[M], error) {
	ticker = strings.ToUpper(ticker)
	feed := market.New(s.app)
	dailySnapshot := feed.DailySnapshot(ctx, ticker, 60)
	bars := core.Array(dailySnapshot["bars"])
	series := feed.IntradaySpark(ctx, ticker)
	spark, at := sparkRow(series)
	if at.After(time.Now().Add(time.Minute)) {
		spark = nil
	}
	freshSpark := spark != nil && time.Since(at) < sparkStaleAfter && !boolean(series["stale"])
	stored := M{"bars": bars, "rawBars": bars, "status": "daily", "stale": true}
	var dailyAt, dailyBarAt time.Time
	if len(bars) > 0 {
		daily, at := dailyRow(bars)
		dailyAt, dailyBarAt = at, at
		stored["asOf"], stored["price"], stored["previousClose"] = daily["asOf"], daily["last"], daily["previousClose"]
		if observed, err := time.Parse(time.RFC3339, core.String(dailySnapshot["asOf"])); err == nil && etDay(observed) == etDay(dailyBarAt) && observed.After(dailyAt) && !observed.After(time.Now().Add(time.Minute)) {
			dailyAt = observed
			stored["asOf"] = dailySnapshot["asOf"]
		}
		stored["fetchedAt"] = dailySnapshot["fetchedAt"]
	}
	if spark != nil && !at.Before(dailyAt) {
		stored["price"], stored["previousClose"] = spark["last"], spark["previousClose"]
		stored["asOf"], stored["fetchedAt"], stored["currency"] = at.UTC().Format(time.RFC3339), series["fetchedAt"], series["currency"]
		stored["status"], stored["stale"] = "stale", !freshSpark
		if freshSpark {
			stored["status"] = "quote"
		}
	}
	key := "research:yahoo:daily:v1:" + ticker
	opts := core.CacheOptions{TTL: 2 * time.Minute, StaleTTL: time.Hour, LockTTL: 10 * time.Second}
	load := func(loadCtx context.Context) (M, error) {
		cacheStatus := s.app.Cache.Status()
		if cacheStatus["configured"] == true && cacheStatus["connected"] != true {
			return nil, core.ErrCacheUnavailable
		}
		data, e := feed.ResearchDailyQuote(loadCtx, ticker)
		if e != nil {
			return nil, e
		}
		root := core.Object(indexed(core.Object(data["chart"])["result"], 0))
		meta := core.Object(root["meta"])
		if _, ok := numeric(meta["regularMarketPrice"]); !ok {
			return nil, errors.New("missing quote")
		}
		quote := core.Object(indexed(core.Object(root["indicators"])["quote"], 0))
		times := core.Array(root["timestamp"])
		rawBars, bars := []any{}, []any{}
		start := len(times) - 60
		if start < 0 {
			start = 0
		}
		for i := start; i < len(times); i++ {
			stamp, ok := numeric(times[i])
			if !ok {
				continue
			}
			bar := M{"time": isoSeconds(stamp)}
			valid := true
			for _, key := range []string{"open", "high", "low", "close", "volume"} {
				bar[key] = indexed(quote[key], i)
				if key != "volume" {
					_, ok := numeric(bar[key])
					valid = valid && ok
				}
			}
			rawBars = append(rawBars, bar)
			if valid {
				bars = append(bars, bar)
			}
		}
		var asOf, previous any
		if n, ok := numeric(meta["regularMarketTime"]); ok {
			asOf = isoSeconds(n)
		}
		if _, ok := numeric(meta["previousClose"]); ok {
			previous = meta["previousClose"]
		}
		return M{"asOf": asOf, "fetchedAt": nowISO(), "currency": meta["currency"], "price": meta["regularMarketPrice"], "previousClose": previous, "bars": bars, "rawBars": rawBars}, nil
	}
	readOnly := len(bars) > 0 && freshSpark && !at.Before(dailyAt) || core.UserFrom(ctx).ID == ""
	var result core.CacheResult[M]
	var err error
	if readOnly {
		result = core.CacheResult[M]{Value: stored, Cached: true, Stale: boolean(stored["stale"])}
		var cached struct {
			Value M     `json:"value"`
			At    int64 `json:"at"`
		}
		hit, _ := s.app.Cache.Get(ctx, "data:"+key, &cached)
		if hit && cached.Value != nil && time.Since(time.UnixMilli(cached.At)) < opts.TTL+opts.StaleTTL {
			result = core.CacheResult[M]{Value: cached.Value, Cached: true, Stale: time.Since(time.UnixMilli(cached.At)) >= opts.TTL}
		} else if len(bars) == 0 && spark == nil {
			return core.CacheResult[M]{}, core.ErrSourceCooldown
		}
	} else {
		result, err = core.Remember(ctx, s.app.Cache, key, opts, load)
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if result.Value == nil {
		if len(bars) == 0 && spark == nil {
			return result, err
		}
		result.Value, result.Cached, result.Stale = stored, true, boolean(stored["stale"])
	}
	value := M{}
	for key, item := range result.Value {
		value[key] = item
	}
	result.Value = value
	loadedBars := core.Array(result.Value["bars"])
	var loadedAt time.Time
	if len(loadedBars) > 0 {
		loadedAt, _ = time.Parse(time.RFC3339, core.String(core.Object(loadedBars[len(loadedBars)-1])["time"]))
	}
	if len(bars) > 0 && (len(loadedBars) == 0 || dailyBarAt.After(loadedAt)) {
		result.Value["bars"], result.Value["rawBars"] = bars, bars
	}
	quotedAt, _ := time.Parse(time.RFC3339, core.String(result.Value["asOf"]))
	storedAt, _ := time.Parse(time.RFC3339, core.String(stored["asOf"]))
	storedFetched, _ := time.Parse(time.RFC3339, core.String(stored["fetchedAt"]))
	quotedFetched, _ := time.Parse(time.RFC3339, core.String(result.Value["fetchedAt"]))
	if storedAt.After(quotedAt) || storedAt.Equal(quotedAt) && storedFetched.After(quotedFetched) {
		for _, key := range []string{"price", "previousClose", "asOf", "fetchedAt", "currency", "status"} {
			result.Value[key] = stored[key]
		}
		result.Stale = boolean(stored["stale"])
	}
	result.Value["stale"] = result.Stale
	return result, nil
}
