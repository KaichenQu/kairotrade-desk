package core

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
)

type cacheInfoHook struct{ sections []string }

func (h *cacheInfoHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *cacheInfoHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *cacheInfoHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() != "info" {
			return next(ctx, cmd)
		}
		section := cmd.Args()[1].(string)
		h.sections = append(h.sections, section)
		if section == "memory" {
			cmd.(*redis.StringCmd).SetVal("# Memory\r\nused_memory:1024\r\nmaxmemory:4096\r\nsecret_field:never-log\r\n")
		} else {
			cmd.(*redis.StringCmd).SetVal("# Stats\r\nevicted_keys:2\r\nexpired_keys:3\r\n")
		}
		return nil
	}
}

func TestCacheWriteBytesAndRedisInfoLog(t *testing.T) {
	c := NewCache("")
	defer c.Close()
	ctx := t.Context()
	for _, key := range []string{"public:quote:v1:one", "private:note:v1:owner:one"} {
		if err := c.Set(ctx, key, "value", time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = c.Get(ctx, "public:quote:v1:one", nil)
	counts := c.Status()["bytesWritten"].(map[string]uint64)
	if counts["public"] != 7 || counts["private"] != 7 {
		t.Fatal(counts)
	}
	closed := NewCache("")
	_ = closed.Close()
	if err := closed.SetShared(ctx, "public:quote:v1:failed", "value", time.Hour); err == nil || len(closed.Status()["bytesWritten"].(map[string]uint64)) != 0 {
		t.Fatal("failed shared write counted", err)
	}
	counts["public"] = 0
	if c.Status()["bytesWritten"].(map[string]uint64)["public"] != 7 {
		t.Fatal("mutable counter snapshot")
	}
	c.client = redis.NewClient(&redis.Options{Addr: "unused:6379"})
	hook := &cacheInfoHook{}
	c.client.AddHook(hook)
	var output bytes.Buffer
	app := &App{Cache: c, Logger: slog.New(slog.NewJSONHandler(&output, nil))}
	used, limit, ok := logCacheStats(ctx, app)
	if used != 1024 || limit != 4096 || !ok {
		t.Fatal(used, limit, ok)
	}
	var event map[string]any
	if err := json.Unmarshal(output.Bytes(), &event); err != nil {
		t.Fatal(err)
	}
	if event["used_memory"] != float64(1024) || event["evicted_keys"] != float64(2) || event["expired_keys"] != float64(3) || strings.Join(hook.sections, ",") != "memory,stats" || strings.Contains(output.String(), "never-log") {
		t.Fatal(event, hook.sections)
	}
}

func TestCacheStatsHourlyAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewCache("")
		defer c.Close()
		var output lockedBuffer
		app := &App{Cache: c, Logger: slog.New(slog.NewJSONHandler(&output, nil))}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); RunCacheStats(ctx, app) }()
		synctest.Wait()
		if strings.Count(output.String(), "cache_stats") != 1 {
			t.Fatal(output.String())
		}
		time.Sleep(59 * time.Minute)
		synctest.Wait()
		if strings.Count(output.String(), "cache_stats") != 1 {
			t.Fatal("logged before hour")
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if strings.Count(output.String(), "cache_stats") != 2 {
			t.Fatal("hourly log missing")
		}
		cancel()
		<-done
	})
}
