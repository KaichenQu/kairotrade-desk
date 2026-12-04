package strategy

import (
	"context"
	"errors"
	"math"
	"sort"
	"sync"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
	"kairotrade/internal/scan"
)

type Service struct {
	app             *core.App
	store           repository
	source          BarSource
	candidates      func(context.Context) ([]string, error)
	now             func() time.Time
	historyStart    func(time.Time, int) (time.Time, error)
	unavailableOnce sync.Once
	importScript    ImportFunc
}

func New(app *core.App, data *scan.Data) *Service {
	scans := scan.NewStore(app)
	return &Service{app: app, store: NewStore(app), source: scanBars{data}, now: time.Now,
		candidates: func(ctx context.Context) ([]string, error) {
			run, _, err := scans.Load(ctx, "")
			if err != nil {
				return nil, ErrUnavailable
			}
			out := []string{}
			if run != nil {
				for _, r := range run.Rows {
					out = append(out, r.Ticker)
				}
			}
			return out, nil
		},
	}
}
func (s *Service) configured() bool {
	return s.readConfigured() && s.app.Cache != nil && s.source != nil && s.app.Get("APCA_API_KEY_ID", "") != "" && s.app.Get("APCA_API_SECRET_KEY", "") != ""
}
func (s *Service) readConfigured() bool {
	return s.app.Get("SUPABASE_URL", "") != "" && s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != ""
}
func (s *Service) logUnavailable() {
	s.unavailableOnce.Do(func() { core.Logger(s.app).Warn("strategies_unavailable") })
}

type RunStats struct{ Strategies, Symbols, Skipped, Errors int }

const runTimeout = 10 * time.Minute
const leaseTTL = 15 * time.Minute

func (s *Service) execute(ctx context.Context) (RunStats, error) {
	stats := RunStats{}
	now := s.now().UTC()
	start, err := tradingStart(now, 40)
	if err != nil {
		return stats, err
	}
	cutoff, err := tradingStart(now, 10)
	if err != nil {
		return stats, err
	}
	stale, err := tradingStart(now, 5)
	if err != nil {
		return stats, err
	}
	capStart, capErr := tradingStart(now, 120)
	if capErr != nil {
		first, _ := market.EquityCalendarYears()
		capStart = time.Date(first, time.January, 1, 0, 0, 0, 0, start.Location())
	}
	attempt, _ := ctx.Value(strategyAttemptKey{}).(strategyAttempt)
	failedSymbols := map[string]bool{}
	definitions, err := s.store.List(ctx)
	if err != nil {
		return stats, err
	}
	candidates, err := s.candidates(ctx)
	if err != nil {
		return stats, err
	}
	type work struct {
		row      Strategy
		existing []Signal
		symbols  []string
		starts   map[string]time.Time
		expired  []Signal
	}
	jobs := []work{}
	all := []string{}
	seen := map[string]bool{}
	starts := map[string]time.Time{}
	for _, row := range definitions {
		if row.Status != "active" {
			continue
		}
		existing, e := s.store.History(ctx, row.ID, start)
		if e != nil {
			return stats, e
		}
		existing = append([]Signal(nil), existing...)
		expired := []Signal{}
		validation := Validate(row.Definition)
		rowStarts := map[string]time.Time{}
		for i, r := range existing {
			if !finalStatus(r.Status) {
				if through := r.replayThrough; through != nil && (through.IsZero() || through.After(now) || through.Before(r.SignalAt) || r.EntryAt != nil && through.Before(*r.EntryAt)) {
					return stats, ErrUnavailable
				}
				if validation.OK() && relocksRisk(row.Definition) && r.replayThrough == nil {
					r.Status, r.ExitAt, r.ExitPrice = "unresolved", nil, nil
					existing[i] = r
					expired = append(expired, r)
					continue
				}
			}
			if r.Status != "open" || r.EntryAt == nil {
				continue
			}
			entry := *r.EntryAt
			if r.SignalAt.Before(entry) {
				entry = r.SignalAt.Add(-30 * time.Minute)
			}
			// Even an early-close date supplies seven half-hour bars.
			warmup := (validation.Stable+13+6)/7 + 1
			historyStart := tradingStart
			if s.historyStart != nil {
				historyStart = s.historyStart
			}
			earlier, e := historyStart(entry, warmup)
			if entry.Before(capStart) || e != nil {
				r.Status = "unresolved"
				r.ExitAt = nil
				r.ExitPrice = nil
				existing[i] = r
				expired = append(expired, r)
				continue
			}
			if earlier.Before(capStart) {
				earlier = capStart
			}
			if earlier.Before(start) {
				if rowStarts[r.Symbol].IsZero() || earlier.Before(rowStarts[r.Symbol]) {
					rowStarts[r.Symbol] = earlier
				}
				if starts[r.Symbol].IsZero() || earlier.Before(starts[r.Symbol]) {
					starts[r.Symbol] = earlier
				}
			}
		}
		followed := []string{}
		for _, r := range existing {
			if !finalStatus(r.Status) {
				followed = append(followed, r.Symbol)
			}
		}
		symbols := universe(candidates, followed)
		jobs = append(jobs, work{row, existing, symbols, rowStarts, expired})
		for _, symbol := range symbols {
			if !seen[symbol] {
				seen[symbol] = true
				all = append(all, symbol)
			}
		}
	}
	if len(jobs) == 0 {
		return stats, nil
	}
	// No writes precede this fetch. A global unavailable error aborts every strategy.
	batch, err := s.fetchWindows(ctx, all, start, now.Add(-16*time.Minute), starts)
	if err != nil {
		return stats, err
	}
	returnedBars := false
	for _, symbol := range all {
		if len(batch.Bars[symbol]) > 0 {
			returnedBars = true
			break
		}
	}
	if !returnedBars || len(batch.Bars["SPY"]) == 0 {
		return stats, ErrUnavailable
	}
	updates := []RunUpdate{}
	for _, job := range jobs {
		update := RunUpdate{StrategyID: job.row.ID, LastRunAt: &now, LastBarAt: job.row.LastBarAt, Signals: append([]Signal{}, job.expired...), DeletePending: []string{}}
		complete := true
		validation := Validate(job.row.Definition)
		if !validation.OK() {
			stats.Errors++
			core.Logger(s.app).Warn("strategy_definition_invalid", "slug", job.row.Slug)
			updates = append(updates, update)
			continue
		}
		stats.Strategies++
		for _, symbol := range job.symbols {
			stats.Symbols++
			if e := batch.Errors[symbol]; e != nil {
				if errors.Is(e, ErrUnavailable) || errors.Is(e, scan.ErrUnavailable) {
					return stats, ErrUnavailable
				}
				stats.Errors++
				complete = false
				failedSymbols[symbol] = true
				core.Logger(s.app).Warn("strategy_symbol_failed", "symbol", symbol, "class", "fetch")
				continue
			}
			from := start
			if earlier, ok := job.starts[symbol]; ok {
				from = earlier
			}
			window := []Bar{}
			for _, bar := range batch.Bars[symbol] {
				if !bar.Time.Before(from) {
					window = append(window, bar)
				}
			}
			bars := sessionBars(window, now)
			existing := []Signal{}
			for _, r := range job.existing {
				if r.Symbol == symbol {
					existing = append(existing, r)
				}
			}
			staleBars := len(bars) > 0 && bars[len(bars)-1].Time.Before(stale)
			missingKey := "public:strategies:missing:v1:" + symbol
			if len(bars) == 0 && len(existing) > 0 {
				var since time.Time
				_, e := s.app.Cache.Get(ctx, missingKey, &since)
				if e != nil {
					return stats, e
				}
				if since.IsZero() {
					since, e = tradingStart(now, 1)
					if e == nil {
						e = s.app.Cache.SetShared(ctx, missingKey, since, 400*24*time.Hour)
					}
					if e != nil {
						return stats, e
					}
				}
				staleBars = !since.After(stale)
			} else if len(bars) > 0 {
				_ = s.app.Cache.Delete(ctx, missingKey)
			}
			if len(bars) < validation.Stable+13 {
				stats.Skipped++
				for _, r := range existing {
					outsideWindow := len(bars) > 0 && r.SignalAt.Before(bars[0].Time.Add(30*time.Minute))
					if !finalStatus(r.Status) && (staleBars || outsideWindow) {
						r.Status = "unresolved"
						r.ExitAt = nil
						r.ExitPrice = nil
						update.Signals = append(update.Signals, r)
					}
				}
				continue
			}
			result, e := evaluateStored(job.row.Definition, bars, existing)
			if e != nil {
				stats.Errors++
				complete = false
				failedSymbols[symbol] = true
				core.Logger(s.app).Warn("strategy_symbol_failed", "symbol", symbol, "class", "evaluate")
				continue
			}
			last := bars[len(bars)-1].Time.Add(30 * time.Minute).UTC()
			if update.LastBarAt == nil || last.After(*update.LastBarAt) {
				update.LastBarAt = &last
			}
			rows, deletes := reconcile(job.row.ID, symbol, bars, result, existing, cutoff, staleBars)
			for i := range rows {
				if !finalStatus(rows[i].Status) {
					rows[i].replayThrough = &last
				}
			}
			update.Signals = append(update.Signals, rows...)
			update.DeletePending = append(update.DeletePending, deletes...)
		}
		if !complete {
			update.LastRunAt = job.row.LastRunAt
			if attempt.Final {
				slot := attempt.Slot.UTC()
				if update.LastRunAt == nil || slot.After(*update.LastRunAt) {
					update.LastRunAt = &slot
				}
			}
		}
		updates = append(updates, update)
	}
	if err = ctx.Err(); err != nil {
		return stats, err
	}
	if len(updates) > 0 {
		if err = s.store.Save(ctx, updates); err != nil {
			return stats, err
		}
	}
	if attempt.Final && len(failedSymbols) > 0 {
		core.Logger(s.app).Warn("strategy_run_incomplete", "slot", attempt.Name, "symbols_failed", len(failedSymbols))
	}
	return stats, nil
}
func finalStatus(status string) bool {
	return status == "target" || status == "stop" || status == "exit" || status == "unresolved"
}
func signalKey(r Signal) string {
	return r.Symbol + "/" + r.Direction + "/" + r.SignalAt.UTC().Format(time.RFC3339Nano)
}

func reconcile(id, symbol string, bars []Bar, result Result, existing []Signal, cutoff time.Time, stale bool) ([]Signal, []string) {
	old := map[string]Signal{}
	for _, r := range existing {
		old[signalKey(r)] = r
	}
	indices := map[time.Time]int{}
	for i, b := range bars {
		indices[b.Time] = i
	}
	desired := []Signal{}
	add := func(r Signal, signalTime time.Time, relocked bool) {
		i, ok := indices[signalTime]
		if !ok {
			return
		}
		r.StrategyID = id
		r.Symbol = symbol
		r.SignalAt = signalTime.Add(30 * time.Minute).UTC()
		r.ReferencePrice = bars[i].Close
		previous, exists := old[signalKey(r)]
		if !exists && (stale || i < result.Stable || r.SignalAt.Before(cutoff)) {
			return
		}
		if exists {
			delete(old, signalKey(r))
			if finalStatus(previous.Status) {
				return
			}
			// An incomplete replay or a price revision must not replace immutable entry and risk levels.
			missingBracket := previous.Status == "open" && (previous.StopPrice != nil && r.StopPrice == nil || previous.TargetPrice != nil && r.TargetPrice == nil)
			if missingBracket || priceChanged(previous.ReferencePrice, r.ReferencePrice) || (previous.EntryPrice != nil && r.EntryPrice != nil && priceChanged(*previous.EntryPrice, *r.EntryPrice)) {
				previous.Status = "unresolved"
				previous.ExitAt = nil
				previous.ExitPrice = nil
				desired = append(desired, previous)
				return
			}
			if previous.Status == "open" && !relocked {
				if previous.StopPrice != nil {
					r.StopPrice = previous.StopPrice
				}
				if previous.TargetPrice != nil {
					r.TargetPrice = previous.TargetPrice
				}
			}
			r.ID = previous.ID
			r.replayThrough = previous.replayThrough
			r.ReferencePrice = previous.ReferencePrice
			if previous.EntryAt != nil {
				if r.Status == "pending" {
					return
				}
				r.EntryAt = previous.EntryAt
				r.EntryPrice = previous.EntryPrice
			}
		}
		if stale && !finalStatus(r.Status) {
			r.Status = "unresolved"
			r.ExitAt = nil
			r.ExitPrice = nil
		}
		desired = append(desired, r)
	}
	for _, trade := range result.Trades {
		status := "open"
		if trade.ExitTime != nil {
			switch trade.ExitReason {
			case "target", "stop":
				status = trade.ExitReason
			default:
				status = "exit"
			}
		}
		add(Signal{Direction: trade.Direction, Status: status, EntryAt: trade.FillTime, EntryPrice: trade.FillPrice, StopPrice: trade.Stop, TargetPrice: trade.Target, ExitAt: trade.ExitTime, ExitPrice: trade.ExitPrice}, trade.SignalTime, trade.Relocks > 0)
	}
	if p := result.State.Pending; p != nil && p.Action == "entry" {
		add(Signal{Direction: p.Direction, Status: "pending", StopPrice: p.Stop, TargetPrice: p.Target}, p.SignalTime, false)
	}
	deletes := []string{}
	keys := []string{}
	for k := range old {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r := old[key]
		if finalStatus(r.Status) {
			continue
		}
		if r.Status == "pending" && !stale && !r.SignalAt.Before(bars[0].Time.Add(30*time.Minute)) {
			deletes = append(deletes, r.ID)
			continue
		}
		r.Status = "unresolved"
		r.ExitAt = nil
		r.ExitPrice = nil
		desired = append(desired, r)
	}
	return desired, deletes
}

func priceChanged(stored, current float64) bool {
	return math.Abs(current-stored) > math.Abs(stored)*0.005
}
