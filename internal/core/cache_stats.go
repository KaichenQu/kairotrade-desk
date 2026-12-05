package core

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// redisMemoryAlertPct of maxmemory in use raises the redisMemory alert; maxmemory 0 means no cap and never alerts.
const redisMemoryAlertPct = 80

// RunCacheStats records Redis eviction counters and serialized cache-write totals hourly, and raises the
// redisMemory alert while Redis memory runs near its cap.
func RunCacheStats(ctx context.Context, app *App) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if used, limit, ok := logCacheStats(ctx, app); ok {
			app.SetAlert("redisMemory", redisMemoryHigh(used, limit))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// logCacheStats logs the counters and returns used_memory and maxmemory when Redis answered INFO memory.
func logCacheStats(ctx context.Context, app *App) (used, limit uint64, ok bool) {
	fields := []any{"bytes_written", app.Cache.Status()["bytesWritten"]}
	if client := app.Cache.Redis(); client != nil {
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		for _, section := range []string{"memory", "stats"} {
			info, err := client.Info(readCtx, section).Result()
			if err != nil {
				fields = append(fields, section+"_unavailable", true)
				continue
			}
			ok = ok || section == "memory"
			for _, line := range strings.Split(info, "\n") {
				key, value, found := strings.Cut(strings.TrimSpace(line), ":")
				if !found || (key != "used_memory" && key != "maxmemory" && key != "evicted_keys" && key != "expired_keys") {
					continue
				}
				if n, err := strconv.ParseUint(value, 10, 64); err == nil {
					fields = append(fields, key, n)
					if key == "used_memory" {
						used = n
					} else if key == "maxmemory" {
						limit = n
					}
				}
			}
		}
	}
	Logger(app).Info("cache_stats", fields...)
	return used, limit, ok
}

func redisMemoryHigh(used, limit uint64) bool {
	return limit > 0 && used*100 >= limit*redisMemoryAlertPct
}
