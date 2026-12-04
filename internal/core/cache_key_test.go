package core

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCacheKeyScopeHelpers(t *testing.T) {
	if key, err := PrivateKey("", "notes", "one"); err == nil || key != "" {
		t.Fatal(key, err)
	}
	first, err := PrivateKey("alice", "notes", "one")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := PrivateKey("bob", "notes", "one")
	if first == second || strings.Contains(first, "alice") || !strings.HasPrefix(first, "private:notes:v1:") {
		t.Fatal(first, second)
	}
	if key := PublicKey("quote", "NVDA"); key != "public:quote:v1:NVDA" {
		t.Fatal(key)
	}
}

func TestCacheRejectsEmptyKeys(t *testing.T) {
	c := NewCache("")
	defer c.Close()
	ctx := context.Background()
	loaderCalls := 0
	key, _ := PrivateKey("", "notes", "one")
	operations := map[string]func() error{
		"Set":       func() error { return c.Set(ctx, key, true, time.Minute) },
		"SetShared": func() error { return c.SetShared(ctx, key, true, time.Minute) },
		"Get":       func() error { _, err := c.Get(ctx, key, nil); return err },
		"Delete":    func() error { return c.Delete(ctx, key) },
		"Acquire":   func() error { _, _, err := c.Acquire(ctx, key, time.Minute); return err },
		"Release":   func() error { return c.Release(ctx, key, "") },
		"Remember": func() error {
			_, err := Remember(ctx, c, key, CacheOptions{TTL: time.Minute}, func(context.Context) (bool, error) { loaderCalls++; return true, nil })
			return err
		},
	}
	for name, operation := range operations {
		t.Run(name, func(t *testing.T) {
			if err := operation(); err == nil {
				t.Fatal("empty key accepted")
			}
		})
	}
	if loaderCalls != 0 {
		t.Fatal("empty key called loader")
	}
	if len(c.memory) != 0 || len(c.locks) != 0 || len(c.writtenBytes) != 0 {
		t.Fatal("empty key changed cache state")
	}
}
