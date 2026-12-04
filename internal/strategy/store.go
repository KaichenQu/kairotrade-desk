package strategy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
	"kairotrade/internal/scan"
)

type Strategy struct {
	ID          string     `json:"id"`
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	OwnerUserID *string    `json:"owner_user_id"`
	Visibility  string     `json:"visibility"`
	Status      string     `json:"status"`
	Definition  Definition `json:"definition"`
	LastRunAt   *time.Time `json:"last_run_at"`
	LastBarAt   *time.Time `json:"last_bar_at"`
}

type Signal struct {
	replayThrough  *time.Time
	ID             string     `json:"id,omitempty"`
	StrategyID     string     `json:"strategy_id"`
	Symbol         string     `json:"symbol"`
	Direction      string     `json:"direction"`
	SignalAt       time.Time  `json:"signal_at"`
	Status         string     `json:"status"`
	ReferencePrice float64    `json:"reference_price"`
	EntryAt        *time.Time `json:"entry_at"`
	EntryPrice     *float64   `json:"entry_price"`
	StopPrice      *float64   `json:"stop_price"`
	TargetPrice    *float64   `json:"target_price"`
	ExitAt         *time.Time `json:"exit_at"`
	ExitPrice      *float64   `json:"exit_price"`
}

// signalRecord carries storage-only replay state without changing public signal JSON.
type signalRecord struct {
	Signal
	ReplayThrough *time.Time `json:"replay_through,omitempty"`
}

type RunUpdate struct {
	StrategyID    string     `json:"strategy_id"`
	LastRunAt     *time.Time `json:"last_run_at"`
	LastBarAt     *time.Time `json:"last_bar_at"`
	Signals       []Signal   `json:"signals"`
	DeletePending []string   `json:"delete_pending"`
}
type repository interface {
	Seed(context.Context, Definition) error
	List(context.Context) ([]Strategy, error)
	ListVisible(context.Context, core.User, bool) ([]Strategy, error)
	FindVisible(context.Context, string, core.User, bool) (*Strategy, error)
	OpenCounts(context.Context, []string) (map[string]int, error)
	Signals(context.Context, string, bool) ([]Signal, error)
	DisplayActive(context.Context, string) ([]Signal, error)
	History(context.Context, string, time.Time) ([]Signal, error)
	Save(context.Context, []RunUpdate) error
	Visibility(context.Context, string, string) error
	Activate(context.Context, string) error
	CreateDraft(context.Context, string, Definition, string) (Strategy, error)
}
type Store struct {
	app      *core.App
	now      func() time.Time
	failures core.FailureLog
}

func NewStore(app *core.App) *Store { return &Store{app: app, now: time.Now} }
func (s *Store) request(ctx context.Context, method, path string, body, out any) error {
	_, err := s.requestStatus(ctx, method, path, body, out)
	return err
}
func (s *Store) requestStatus(ctx context.Context, method, path string, body, out any) (int, error) {
	key := s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "")
	base := s.app.Get("SUPABASE_URL", "")
	if key == "" || base == "" {
		return 0, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	headers := map[string]string{"apikey": key, "Authorization": "Bearer " + key}
	if out == nil {
		headers["Prefer"] = "return=minimal"
	} else if method == http.MethodPatch || method == http.MethodPost {
		headers["Prefer"] = "return=representation"
	}
	status, err := core.FetchJSON(ctx, &client, method, strings.TrimRight(base, "/")+"/rest/v1/"+path, headers, body, out)
	if err != nil {
		s.failures.Log(s.app, "strategy_store_failed", s.now(), scan.FailureOp(method, path), status, "", err)
		return status, ErrUnavailable
	}
	return status, nil
}
func (s *Store) Seed(ctx context.Context, def Definition) error {
	var skipped bool
	err := s.request(ctx, "POST", "rpc/seed_builtin_strategy", map[string]any{"p_definition": def}, &skipped)
	if err == nil && skipped {
		core.Logger(s.app).Warn("strategy_builtin_seed_skipped", "slug", "c41-core-v2")
	}
	return err
}
func (s *Store) List(ctx context.Context) ([]Strategy, error) {
	out := []Strategy{}
	// Import caps rendered definitions at 256 KiB, so 100 rows plus metadata
	// stay below FetchJSON's 32 MiB response limit.
	for offset := 0; ; offset += 100 {
		type metadata Strategy
		var page []struct {
			metadata
			Definition json.RawMessage `json:"definition"`
		}
		q := url.Values{"select": {"*"}, "order": {"slug.asc"}, "limit": {"100"}, "offset": {strconv.Itoa(offset)}}
		if err := s.request(ctx, "GET", "strategies?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, record := range page {
			def, err := Decode(record.Definition)
			if err != nil {
				core.Logger(s.app).Warn("strategy_definition_decode_failed", "id", record.ID)
				continue
			}
			row := Strategy(record.metadata)
			row.Definition = def
			out = append(out, row)
		}
		if len(page) < 100 {
			return out, nil
		}
	}
}
func (s *Store) Signals(ctx context.Context, id string, active bool) ([]Signal, error) {
	out := []Signal{}
	for offset := 0; ; offset += 500 {
		q := url.Values{"select": {"*"}, "strategy_id": {"eq." + id}, "order": {"signal_at.desc,symbol.asc,direction.asc"}, "limit": {"100"}, "status": {"not.in.(pending,open,unresolved)"}}
		if active {
			q.Set("status", "in.(pending,open)")
			q.Set("limit", "500")
			q.Set("offset", strconv.Itoa(offset))
		}
		var page []Signal
		if err := s.request(ctx, "GET", "strategy_signals?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page...)
		if !active || len(page) < 500 {
			return out, nil
		}
	}
}

// DisplayActive bounds the detail response, including unresolved rows. Tracking
// queries use Signals instead so older pending/open rows still count and run.
func (s *Store) DisplayActive(ctx context.Context, id string) ([]Signal, error) {
	out := []Signal{}
	q := url.Values{"select": {"*"}, "strategy_id": {"eq." + id}, "order": {"signal_at.desc,symbol.asc,direction.asc"}, "limit": {"500"}, "status": {"in.(pending,open,unresolved)"}}
	if err := s.request(ctx, "GET", "strategy_signals?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// history covers all existing rows in the evaluation window and all followed rows.
func (s *Store) History(ctx context.Context, id string, start time.Time) ([]Signal, error) {
	out := []Signal{}
	for offset := 0; ; offset += 500 {
		q := url.Values{"or": {"(signal_at.gte." + start.UTC().Format(time.RFC3339) + ",status.in.(pending,open))"}, "select": {"*"}, "strategy_id": {"eq." + id}, "order": {"signal_at.asc,symbol.asc,direction.asc"}, "limit": {"500"}, "offset": {strconv.Itoa(offset)}}
		var page []signalRecord
		if err := s.request(ctx, "GET", "strategy_signals?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, record := range page {
			row := record.Signal
			row.replayThrough = record.ReplayThrough
			out = append(out, row)
		}
		if len(page) < 500 {
			return out, nil
		}
	}
}
func (s *Store) Save(ctx context.Context, updates []RunUpdate) error {
	payload := make([]struct {
		RunUpdate
		Signals []signalRecord `json:"signals"`
	}, len(updates))
	for i, update := range updates {
		payload[i].RunUpdate = update
		payload[i].Signals = make([]signalRecord, len(update.Signals))
		for j, signal := range update.Signals {
			payload[i].Signals[j] = signalRecord{Signal: signal, ReplayThrough: signal.replayThrough}
		}
	}
	return s.request(ctx, "POST", "rpc/apply_strategy_run", map[string]any{"payload": payload}, nil)
}
func (s *Store) Visibility(ctx context.Context, id, visibility string) error {
	q := url.Values{"id": {"eq." + id}}
	return s.request(ctx, "PATCH", "strategies?"+q.Encode(), map[string]any{"visibility": visibility, "updated_at": time.Now().UTC()}, nil)
}

var ErrNotDraft = errors.New("strategy is not a draft")

func (s *Store) Activate(ctx context.Context, id string) error {
	q := url.Values{"id": {"eq." + id}, "status": {"eq.draft"}, "select": {"id"}}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := s.request(ctx, "PATCH", "strategies?"+q.Encode(), map[string]any{"status": "active", "updated_at": time.Now().UTC()}, &rows); err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrNotDraft
	}
	return nil
}

var ErrSlugConflict = errors.New("strategy slug already exists")

func (s *Store) CreateDraft(ctx context.Context, slug string, def Definition, owner string) (Strategy, error) {
	if reservedImportSlug(slug) {
		return Strategy{}, ErrSlugConflict
	}
	type metadata Strategy
	var rows []struct {
		metadata
		Definition json.RawMessage `json:"definition"`
	}
	status, err := s.requestStatus(ctx, "POST", "strategies?select=id,slug,name,owner_user_id,visibility,status,last_run_at,last_bar_at", map[string]any{"slug": slug, "name": def.Name, "definition": def, "status": "draft", "visibility": "private", "owner_user_id": owner}, &rows)
	if status == http.StatusConflict {
		return Strategy{}, ErrSlugConflict
	}
	if err != nil || len(rows) != 1 {
		return Strategy{}, ErrUnavailable
	}
	row := Strategy(rows[0].metadata)
	row.Definition = def
	return row, nil
}

func visibilityQuery(user core.User, builtinOwner bool) string {
	clauses := []string{"and(status.eq.active,visibility.eq.public)"}
	if user.ID != "" {
		clauses = append(clauses, "owner_user_id.eq."+strconv.Quote(user.ID))
	}
	if builtinOwner {
		clauses = append(clauses, "owner_user_id.is.null")
	}
	return "(" + strings.Join(clauses, ",") + ")"
}

const strategyMetadata = "id,slug,name,owner_user_id,visibility,status,last_run_at,last_bar_at,source:definition->source,timeframe:definition->>timeframe"

func (s *Store) ListVisible(ctx context.Context, user core.User, builtinOwner bool) ([]Strategy, error) {
	out := []Strategy{}
	for offset := 0; ; offset += 100 {
		type metadata Strategy
		var page []json.RawMessage
		q := url.Values{"definition->>version": {"eq.1"}, "select": {strategyMetadata}, "or": {visibilityQuery(user, builtinOwner)}, "order": {"slug.asc"}, "limit": {"100"}, "offset": {strconv.Itoa(offset)}}
		if err := s.request(ctx, "GET", "strategies?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, raw := range page {
			var record struct {
				metadata
				Definition json.RawMessage `json:"definition"`
				Source     Source          `json:"source"`
				Timeframe  string          `json:"timeframe"`
			}
			if err := json.Unmarshal(raw, &record); err != nil {
				s.failures.Log(s.app, "strategy_store_failed", s.now(), "GET strategies", 200, "decode", err)
				continue
			}
			row := Strategy(record.metadata)
			row.Definition.Source, row.Definition.Timeframe = record.Source, record.Timeframe
			// Compatibility with stores returning full rows rather than a projection.
			if len(record.Definition) > 0 {
				def, err := Decode(record.Definition)
				if err != nil {
					s.failures.Log(s.app, "strategy_store_failed", s.now(), "GET strategies", 200, "decode", err)
					continue
				}
				row.Definition = def
			}
			out = append(out, row)
		}
		if len(page) < 100 {
			return out, nil
		}
	}
}
func (s *Store) FindVisible(ctx context.Context, slug string, user core.User, builtinOwner bool) (*Strategy, error) {
	q := url.Values{"definition->>version": {"eq.1"}, "select": {"*"}, "slug": {"eq." + slug}, "or": {visibilityQuery(user, builtinOwner)}, "limit": {"1"}}
	type metadata Strategy
	var rows []struct {
		metadata
		Definition json.RawMessage `json:"definition"`
	}
	if err := s.request(ctx, "GET", "strategies?"+q.Encode(), nil, &rows); err != nil {
		return nil, err
	}
	for _, record := range rows {
		if record.Slug != slug {
			continue
		}
		def, err := Decode(record.Definition)
		if err != nil {
			continue
		}
		row := Strategy(record.metadata)
		row.Definition = def
		return &row, nil
	}
	return nil, nil
}

const openCountRowLimit = 500

// OpenCounts omits all counts when a bounded page may be truncated.
func (s *Store) OpenCounts(ctx context.Context, ids []string) (map[string]int, error) {
	out := map[string]int{}
	for _, id := range ids {
		out[id] = 0
	}
	for start := 0; start < len(ids); start += 100 {
		group := ids[start:min(start+100, len(ids))]
		quoted := make([]string, len(group))
		for i, id := range group {
			quoted[i] = strconv.Quote(id)
		}
		q := url.Values{"select": {"strategy_id"}, "strategy_id": {"in.(" + strings.Join(quoted, ",") + ")"}, "status": {"eq.open"}, "limit": {strconv.Itoa(openCountRowLimit)}}
		var rows []struct {
			StrategyID string `json:"strategy_id"`
		}
		if err := s.request(ctx, "GET", "strategy_signals?"+q.Encode(), nil, &rows); err != nil {
			return nil, err
		}
		if len(rows) >= openCountRowLimit {
			s.failures.Log(s.app, "strategy_open_counts_unknown", s.now(), "GET strategy_signals", 200, "limit", ErrUnavailable)
			return map[string]int{}, nil
		}
		for _, row := range rows {
			if _, requested := out[row.StrategyID]; requested {
				out[row.StrategyID]++
			}
		}
	}
	return out, nil
}
