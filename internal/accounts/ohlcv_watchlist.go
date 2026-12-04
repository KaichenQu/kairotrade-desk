package accounts

import (
	"context"
	"errors"
	"time"

	"kairotrade/internal/core"
)

// OwnerWatchlist reads only the configured owner's first 50 interests with the service role.
func (s *Service) OwnerWatchlist(ctx context.Context) ([][2]string, error) {
	if !s.enabled() {
		return nil, errors.New("owner watchlist unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	owner, err := s.resolveOwnerID(ctx)
	if err != nil {
		return nil, errors.New("owner watchlist unresolved")
	}
	rows, err := s.sb(ctx, "GET", "watchlist?"+query(map[string]string{"select": "symbol,exchange", "user_id": "eq." + owner, "order": "sort.asc,created_at.asc", "limit": "50"}), nil, "")
	if err != nil {
		return nil, errors.New("owner watchlist unavailable")
	}
	out := [][2]string{}
	for _, raw := range core.Array(rows) {
		row := core.Object(raw)
		out = append(out, [2]string{core.String(row["symbol"]), core.String(row["exchange"])})
		if len(out) == 50 {
			break
		}
	}
	return out, nil
}
