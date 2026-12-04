package scan

import (
	"context"
	"kairotrade/internal/core"
	"net/url"
	"time"
)

// Run's JSON omits commentary and accounting; shared internal snapshots keep both.
type runSnapshot struct {
	Revision string    `json:"revision,omitempty"`
	Run      Run       `json:"run"`
	Rows     []Row     `json:"rows"`
	Inputs   []Input   `json:"inputs"`
	Free     TierUsage `json:"free"`
	Paid     TierUsage `json:"paid"`
	Dates    []string  `json:"dates,omitempty"`
}

func snapshotRun(run Run, dates []string) runSnapshot {
	inputs := make([]Input, len(run.Rows))
	for i, row := range run.Rows {
		inputs[i] = row.Input
	}
	return runSnapshot{Run: run, Rows: run.Rows, Inputs: inputs, Free: run.Free, Paid: run.Paid, Dates: dates}
}
func (v runSnapshot) restored() Run {
	run := v.Run
	run.Rows = v.Rows
	for i := range run.Rows {
		if i < len(v.Inputs) {
			run.Rows[i].Input = v.Inputs[i]
		}
	}
	run.Free = v.Free
	run.Paid = v.Paid
	return run
}
func pendingRunKey(date, phase string) string {
	return "public:scan:pending-save:v1:" + date + ":" + phase
}
func (s *Service) pendingRun(ctx context.Context, date, phase string) (Run, bool, error) {
	var snapshot runSnapshot
	hit, err := s.app.Cache.Get(ctx, pendingRunKey(date, phase), &snapshot)
	if err != nil {
		s.discardPending(ctx, date, phase, 0, "decode")
		return Run{}, false, nil
	}
	if !hit {
		return Run{}, false, nil
	}
	if snapshot.Run.TradeDate != date || snapshot.Run.Phase != phase || snapshot.Run.GeneratedAt.IsZero() {
		s.discardPending(ctx, date, phase, 1, "key")
		return Run{}, false, nil
	}
	run := snapshot.restored()
	for i := range run.Rows {
		row := &run.Rows[i]
		for _, tier := range []struct {
			comment **Comment
			usage   *TierUsage
		}{{&row.Free, &run.Free}, {&row.Paid, &run.Paid}} {
			before := *tier.comment
			*tier.comment = checkedComment(before, commentPrices(row.Candidate))
			if before != nil && *tier.comment == nil {
				if tier.usage.Status == "complete" {
					tier.usage.Status = "partial"
				}
				s.pendingWarnings[2].Do(func() { core.Logger(s.app).Warn("scan_pending_invalid", "class", "comment") })
			}
		}
	}
	return run, true, nil
}
func (s *Service) discardPending(ctx context.Context, date, phase string, index int, class string) {
	s.pendingWarnings[index].Do(func() { core.Logger(s.app).Warn("scan_pending_invalid", "class", class) })
	_ = s.app.Cache.Delete(ctx, pendingRunKey(date, phase))
}

func (s *Service) saveCommentRun(ctx context.Context, run Run) (bool, error) {
	current, err := s.store.generation(ctx, run.TradeDate, run.Phase)
	if err != nil {
		return false, err
	}
	applied := current.Before(run.GeneratedAt)
	if !applied {
		s.store.invalidateReadCache(ctx, current)
	}
	if applied {
		if err = s.store.Save(ctx, run); err != nil {
			return false, err
		}
	}
	if err = s.app.Cache.Delete(ctx, pendingRunKey(run.TradeDate, run.Phase)); err != nil {
		return false, err
	}
	return applied, nil
}
func (s *Store) generation(ctx context.Context, date, phase string) (time.Time, error) {
	q := url.Values{"select": {"generated_at"}, "trade_date": {"eq." + date}, "phase": {"eq." + phase}, "limit": {"1"}}
	var rows []struct {
		At time.Time `json:"generated_at"`
	}
	if err := s.request(ctx, "GET", "scan_runs?"+q.Encode(), nil, &rows); err != nil {
		return time.Time{}, err
	}
	if len(rows) == 0 {
		return time.Time{}, nil
	}
	return rows[0].At, nil
}
