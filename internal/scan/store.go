package scan

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type Comment struct {
	Quality    string   `json:"quality"`
	Catalyst   string   `json:"catalyst"`
	RiskFlags  []string `json:"riskFlags"`
	Text       string   `json:"comment"`
	CatalystEn string   `json:"catalystEn,omitempty"`
	TextEn     string   `json:"commentEn,omitempty"`
}
type TierUsage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
	Status           string  `json:"status"`
}
type Run struct {
	AppliedPending     bool           `json:"-"`
	ID                 string         `json:"id"`
	TradeDate          string         `json:"trade_date"`
	Phase              string         `json:"phase"`
	Feed               string         `json:"feed"`
	GeneratedAt        time.Time      `json:"generated_at"`
	OptionsFlowEnabled bool           `json:"options_flow_enabled"`
	Excluded           []Excluded     `json:"excluded"`
	ExcludedCounts     map[string]int `json:"excluded_counts"`
	Coverage           Coverage       `json:"coverage"`
	Free               TierUsage      `json:"-"`
	Paid               TierUsage      `json:"-"`
	Rows               []Row          `json:"-"`
}
type Row struct {
	Candidate
	Free *Comment
	Paid *Comment
}
type Store struct {
	app      *core.App
	now      func() time.Time
	failures core.FailureLog
}

func NewStore(app *core.App) *Store { return &Store{app: app, now: time.Now} }
func (s *Store) configured() bool {
	return s.app.Get("SUPABASE_URL", "") != "" && s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != ""
}
func (s *Store) request(ctx context.Context, method, path string, body, out any) error {
	if !s.configured() {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	key := s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "")
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	headers := map[string]string{"apikey": key, "Authorization": "Bearer " + key}
	if out == nil {
		headers["Prefer"] = "return=minimal"
	}
	status, err := core.FetchJSON(ctx, &client, method, strings.TrimRight(s.app.Get("SUPABASE_URL", ""), "/")+"/rest/v1/"+path, headers, body, out)
	if err != nil {
		s.failures.Log(s.app, "scan_store_failed", s.now(), FailureOp(method, path), status, "", err)
		return ErrUnavailable
	}
	return nil
}

var candidateColumns = map[string]string{"changePct": "change_pct", "noChase": "no_chase", "rPct": "r_pct", "maxHoldDays": "max_hold_days", "target1": "target1"}

func nullable(v float64) any {
	if positive(v) {
		return v
	}
	return nil
}
func candidateRecord(row Row, rank int) map[string]any {
	raw, _ := json.Marshal(row.Candidate)
	v := map[string]any{}
	_ = json.Unmarshal(raw, &v)
	for api, db := range candidateColumns {
		v[db] = v[api]
		if api != db {
			delete(v, api)
		}
	}
	in := row.Input
	v["rank"] = rank
	v["open"], v["high"], v["low"], v["vwap"], v["volume"] = in.Today.Open, in.Today.High, in.Today.Low, nullable(in.Today.VWAP), in.Today.Volume
	v["bar_at"], v["previous_close"] = in.Today.Time, in.PreviousClose
	v["avg_volume"], v["atr14"], v["sma10"], v["sma50"], v["sma200"], v["market_cap"] = in.AvgVolume, in.ATR14, nullable(in.SMA10), nullable(in.SMA50), nullable(in.SMA200), in.MarketCap
	for tier, c := range map[string]*Comment{"free": row.Free, "paid": row.Paid} {
		v[tier+"_quality"], v[tier+"_catalyst"], v[tier+"_risk_flags"], v[tier+"_comment_zh"] = nil, nil, nil, nil
		if c = checkedComment(c, commentPrices(row.Candidate)); c != nil {
			v[tier+"_quality"], v[tier+"_catalyst"], v[tier+"_risk_flags"], v[tier+"_comment_zh"] = c.Quality, filteredCatalyst(c.Catalyst, commentPrices(row.Candidate)), c.RiskFlags, c.Text
		}
	}
	return v
}

// The existing SQL columns hold Chinese. Keep English for the recent-run history
// under the immutable generation time, so an older read cannot pick up a newer run’s copy.
func scanCommentKey(run Run) string {
	return "public:scan:comments-en:v1:" + run.TradeDate + ":" + run.Phase + ":" + run.GeneratedAt.UTC().Format(time.RFC3339Nano)
}

type englishScanComment struct {
	Ticker   string
	Tier     string
	Text     string
	Catalyst string
}

func (s *Store) Save(ctx context.Context, run Run) error {
	if run.Excluded == nil {
		run.Excluded = []Excluded{}
	}
	if run.ExcludedCounts == nil {
		run.ExcludedCounts = map[string]int{}
	}
	raw, _ := json.Marshal(run)
	record := map[string]any{}
	_ = json.Unmarshal(raw, &record)
	delete(record, "id")
	for tier, u := range map[string]TierUsage{"free": run.Free, "paid": run.Paid} {
		record[tier+"_prompt_tokens"], record[tier+"_completion_tokens"], record[tier+"_estimated_cost"], record[tier+"_comment_status"] = u.PromptTokens, u.CompletionTokens, u.Cost, u.Status
	}
	rows := []map[string]any{}
	var english []englishScanComment
	for i, row := range run.Rows {
		rows = append(rows, candidateRecord(row, i+1))
		for tier, comment := range map[string]*Comment{"free": row.Free, "paid": row.Paid} {
			if c := checkedComment(comment, commentPrices(row.Candidate)); c != nil && (c.TextEn != "" || c.CatalystEn != "") {
				english = append(english, englishScanComment{row.Ticker, tier, c.TextEn, c.CatalystEn})
			}
		}
	}
	if len(english) != 0 && s.app.Cache != nil {
		// Publish before replacing the run. Until the generation is in SQL, readers cannot see the English copy.
		// A cache outage only loses that copy (English readers see "—"); the run, its levels and the push still go through.
		if err := s.app.Cache.SetShared(ctx, scanCommentKey(run), english, 90*24*time.Hour); err != nil {
			core.Logger(s.app).Warn("scan_english_comments_unsaved", "class", "cache")
		}
	}
	if err := s.request(ctx, "POST", "rpc/replace_scan_run", map[string]any{"payload": map[string]any{"run": record, "candidates": rows}}, nil); err != nil {
		return err
	}
	s.invalidateReadCache(ctx, run.GeneratedAt)
	return nil
}
func decodeRun(raw map[string]json.RawMessage) (Run, error) {
	b, _ := json.Marshal(raw)
	var run Run
	if err := json.Unmarshal(b, &run); err != nil {
		return run, ErrUnavailable
	}
	if err := json.Unmarshal(raw["paid_comment_status"], &run.Paid.Status); err != nil {
		return run, ErrUnavailable
	}
	var records []map[string]json.RawMessage
	if err := json.Unmarshal(raw["scan_candidates"], &records); err != nil {
		return run, ErrUnavailable
	}
	run.Rows = []Row{}
	for _, record := range records {
		for api, db := range candidateColumns {
			record[api] = record[db]
		}
		b, _ := json.Marshal(record)
		var c Candidate
		if json.Unmarshal(b, &c) != nil {
			return run, ErrUnavailable
		}
		if previous, present := record["previous_close"]; present {
			if json.Unmarshal(previous, &c.Input.PreviousClose) != nil || !positive(c.Input.PreviousClose) {
				c.Input.PreviousClose = 0
			}
		}
		row := Row{Candidate: c}
		for tier, dst := range map[string]**Comment{"free": &row.Free, "paid": &row.Paid} {
			var quality *string
			_ = json.Unmarshal(record[tier+"_quality"], &quality)
			if quality == nil {
				continue
			}
			comment := &Comment{Quality: *quality}
			if json.Unmarshal(record[tier+"_catalyst"], &comment.Catalyst) != nil || json.Unmarshal(record[tier+"_risk_flags"], &comment.RiskFlags) != nil || json.Unmarshal(record[tier+"_comment_zh"], &comment.Text) != nil {
				return run, ErrUnavailable
			}
			*dst = comment
		}
		run.Rows = append(run.Rows, row)
	}
	if run.Excluded == nil {
		run.Excluded = []Excluded{}
	}
	if run.ExcludedCounts == nil {
		run.ExcludedCounts = map[string]int{}
	}
	return run, nil
}
func (s *Store) load(ctx context.Context, date string) (*Run, []string, error) {
	var days []struct {
		Date string `json:"trade_date"`
	}
	// At most two phases per date: 60 rows cover the last 30 distinct trade dates.
	if err := s.request(ctx, "GET", "scan_runs?select=trade_date&order=trade_date.desc&limit=60", nil, &days); err != nil {
		return nil, nil, err
	}
	dates := []string{}
	for _, v := range days {
		if len(dates) == 0 || dates[len(dates)-1] != v.Date {
			dates = append(dates, v.Date)
			if len(dates) == 30 {
				break
			}
		}
	}
	if date == "" {
		if len(dates) == 0 {
			return nil, dates, nil
		}
		date = dates[0]
	}
	q := url.Values{"select": {"*,scan_candidates(*)"}, "trade_date": {"lte." + date}, "order": {"trade_date.desc,phase.asc"}, "limit": {"1"}, "scan_candidates.order": {"rank.asc"}}
	var runs []map[string]json.RawMessage
	if err := s.request(ctx, "GET", "scan_runs?"+q.Encode(), nil, &runs); err != nil {
		return nil, nil, err
	}
	if len(runs) == 0 {
		return nil, dates, nil
	}
	run, err := decodeRun(runs[0])
	if err != nil {
		return nil, dates, err
	}
	if s.app.Cache != nil {
		var english []englishScanComment
		if hit, err := s.app.Cache.Get(ctx, scanCommentKey(run), &english); err == nil && hit {
			for i := range run.Rows {
				row := &run.Rows[i]
				for _, text := range english {
					if row.Ticker != text.Ticker {
						continue
					}
					comment := row.Free
					if text.Tier == "paid" {
						comment = row.Paid
					}
					if comment != nil {
						comment.TextEn, comment.CatalystEn = text.Text, text.Catalyst
					}
				}
			}
		}
	}
	listed := false
	for _, date := range dates {
		listed = listed || date == run.TradeDate
	}
	if !listed {
		// Keep the served historical date navigable alongside the newest dates.
		if len(dates) == 30 {
			dates = dates[:29]
		}
		dates = append(dates, run.TradeDate)
	}
	return &run, dates, err
}
func (s *Store) HasRun(ctx context.Context, date, phase string) (bool, error) {
	q := url.Values{"select": {"id"}, "trade_date": {"eq." + date}, "phase": {"eq." + phase}, "limit": {"1"}}
	var rows []struct {
		ID string `json:"id"`
	}
	err := s.request(ctx, "GET", "scan_runs?"+q.Encode(), nil, &rows)
	return len(rows) > 0, err
}
func (s *Store) MonthlyCost(ctx context.Context, now time.Time) (float64, float64, error) {
	var costs struct {
		Free float64 `json:"free"`
		Paid float64 `json:"paid"`
	}
	month := now.UTC().Format("2006-01") + "-01"
	if err := s.request(ctx, "POST", "rpc/scan_month_cost", map[string]any{"p_month": month}, &costs); err != nil {
		return 0, 0, err
	}
	return costs.Free, costs.Paid, nil
}

// ReserveComment persists the worst-case charge before any model call. Empty ID means budget exhausted.
func (s *Store) ReserveComment(ctx context.Context, now time.Time, tier string, cost, budget float64) (string, error) {
	var id *string
	err := s.request(ctx, "POST", "rpc/reserve_scan_comment", map[string]any{"p_month": now.UTC().Format("2006-01") + "-01", "p_tier": tier, "p_cost": cost, "p_budget": budget}, &id)
	if err != nil {
		return "", err
	}
	if id == nil {
		return "", nil
	}
	return *id, nil
}
func (s *Store) SettleComment(ctx context.Context, id string, prompt, completion int, cost float64) error {
	return s.request(ctx, "POST", "rpc/settle_scan_comment", map[string]any{"p_id": id, "p_prompt_tokens": prompt, "p_completion_tokens": completion, "p_cost": cost}, nil)
}

const (
	scanReadRevision       = "public:scan:read-revision:v1"
	scanDecodedCachePrefix = "public:scan:decoded:v2:"
)

func (s *Store) invalidateReadCache(ctx context.Context, generated time.Time) {
	if s.app.Cache != nil {
		_ = s.app.Cache.SetShared(ctx, scanReadRevision, generated.UTC().Format(time.RFC3339Nano), ScanMarkerTTL)
	}
}
func (s *Store) Load(ctx context.Context, date string) (*Run, []string, error) {
	key := scanDecodedCachePrefix + date
	revision := ""
	if s.app.Cache != nil {
		_, _ = s.app.Cache.Get(ctx, scanReadRevision, &revision)
		var saved runSnapshot
		if hit, err := s.app.Cache.Get(ctx, key, &saved); err == nil && hit && saved.Revision == revision {
			run := saved.restored()
			return &run, saved.Dates, nil
		}
	}
	run, dates, err := s.load(ctx, date)
	if err == nil && run != nil && s.app.Cache != nil {
		saved := snapshotRun(*run, dates)
		saved.Revision = revision
		_ = s.app.Cache.Set(ctx, key, saved, 60*time.Second)
	}
	return run, dates, err
}
