package market

import (
	"context"
	"time"

	"kairotrade/internal/core"
)

// SnapshotStore is the shared storage the market service keeps snapshots, leases and attempt markers in.
// *core.Cache satisfies it in both modes: Redis when REDIS_URL is set, the in-process cache otherwise.
type SnapshotStore interface {
	Get(ctx context.Context, key string, out any) (bool, error)
	Set(ctx context.Context, key string, val any, ttl time.Duration) error
	SetShared(ctx context.Context, key string, val any, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	Acquire(ctx context.Context, key string, ttl time.Duration) (string, bool, error)
	Release(ctx context.Context, key, token string) error
}

var _ SnapshotStore = (*core.Cache)(nil)

// store reads app.Cache on every call: ai.New installs a cache after market.New when none was configured,
// and tests swap it to simulate outages, so the service must not capture it at construction.
func (s *Service) store() SnapshotStore { return s.app.Cache }
