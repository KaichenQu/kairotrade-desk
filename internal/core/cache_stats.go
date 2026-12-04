package core

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// RunCacheStats records Redis eviction counters and serialized cache-write totals hourly.
func RunCacheStats(ctx context.Context, app *App) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for ctx.Err() == nil {
		logCacheStats(ctx, app)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func logCacheStats(ctx context.Context, app *App) {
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
			for _, line := range strings.Split(info, "\n") {
				key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
				if !ok || (key != "used_memory" && key != "evicted_keys" && key != "expired_keys") {
					continue
				}
				if n, err := strconv.ParseUint(value, 10, 64); err == nil {
					fields = append(fields, key, n)
				}
			}
		}
	}
	Logger(app).Info("cache_stats", fields...)
}
