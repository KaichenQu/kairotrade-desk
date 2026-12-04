package strategy

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"kairotrade/internal/core"
)

type strategyView struct {
	Slug       string     `json:"slug"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Visibility string     `json:"visibility"`
	Builtin    bool       `json:"builtin"`
	CanEdit    bool       `json:"canEdit"`
	Source     sourceView `json:"source"`
	Timeframe  string     `json:"timeframe"`
	LastRunAt  *time.Time `json:"lastRunAt"`
	LastBarAt  *time.Time `json:"lastBarAt"`
	OpenCount  *int       `json:"openCount,omitempty"`
}
type sourceView struct {
	Author    string `json:"author"`
	License   string `json:"license"`
	Copyright string `json:"copyright"`
}
type signalView struct {
	Symbol         string     `json:"symbol"`
	Direction      string     `json:"direction"`
	SignalAt       time.Time  `json:"signalAt"`
	Status         string     `json:"status"`
	ReferencePrice float64    `json:"referencePrice"`
	EntryAt        *time.Time `json:"entryAt"`
	EntryPrice     *float64   `json:"entryPrice"`
	StopPrice      *float64   `json:"stopPrice"`
	TargetPrice    *float64   `json:"targetPrice"`
	ExitAt         *time.Time `json:"exitAt"`
	ExitPrice      *float64   `json:"exitPrice"`
	Provisional    bool       `json:"provisional"`
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/strategies", s.list)
	mux.HandleFunc("POST /api/strategies/import", s.importDefinition)
	mux.HandleFunc("GET /api/strategies/{slug}", s.detail)
	mux.HandleFunc("PATCH /api/strategies/{slug}", s.patch)
}
func (s *Service) unavailable(w http.ResponseWriter, r *http.Request) {
	s.logUnavailable()
	core.JSON(w, 503, map[string]any{"status": "unavailable", "code": "STRATEGIES_UNAVAILABLE", "error": core.RequestLanguage(r).Text("策略暂不可用。", "Strategies are temporarily unavailable."), "strategies": []any{}, "signals": []any{}, "canImport": s.canImport(core.UserFrom(r.Context()))})
}
func (s *Service) authorized(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "private, no-store")
	if core.UserFrom(r.Context()).ID == "" {
		core.JSON(w, 401, map[string]any{"code": "AUTH_REQUIRED", "error": core.RequestLanguage(r).Text("请先登录。", "Please sign in.")})
		return false
	}
	if !s.readConfigured() {
		s.unavailable(w, r)
		return false
	}
	return true
}
func (s *Service) siteOwner(user core.User) bool { return s.app.IsOwner(user) }
func (s *Service) canEdit(row Strategy, user core.User) bool {
	return user.ID != "" && ((row.OwnerUserID != nil && *row.OwnerUserID == user.ID) || (row.OwnerUserID == nil && s.siteOwner(user)))
}
func (s *Service) visible(row Strategy, user core.User) bool {
	return s.canEdit(row, user) || (row.Status == "active" && row.Visibility == "public")
}
func (s *Service) view(row Strategy, user core.User, open int, lang core.Language) strategyView {
	source := row.Definition.Source
	name := row.Name
	if lang == core.Chinese && row.OwnerUserID == nil && row.Slug == "c41-core-v2" {
		name = lang.Text("C41 核心策略 v2", "C41 Core Strategy v2")
	}
	return strategyView{Slug: row.Slug, Name: name, Status: row.Status, Visibility: row.Visibility, Builtin: row.OwnerUserID == nil, CanEdit: s.canEdit(row, user), Source: sourceView{source.Author, source.License, source.Copyright}, Timeframe: row.Definition.Timeframe, LastRunAt: row.LastRunAt, LastBarAt: row.LastBarAt, OpenCount: &open}
}
func countOpen(rows []Signal) int {
	n := 0
	for _, r := range rows {
		if r.Status == "open" {
			n++
		}
	}
	return n
}
func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	rows, err := s.store.ListVisible(r.Context(), core.UserFrom(r.Context()), s.siteOwner(core.UserFrom(r.Context())))
	if err != nil {
		s.unavailable(w, r)
		return
	}
	user := core.UserFrom(r.Context())
	visible := []Strategy{}
	ids := []string{}
	for _, row := range rows {
		if s.visible(row, user) {
			visible = append(visible, row)
			ids = append(ids, row.ID)
		}
	}
	counts, err := s.store.OpenCounts(r.Context(), ids)
	if err != nil {
		s.unavailable(w, r)
		return
	}
	views := []strategyView{}
	for _, row := range visible {
		view := s.view(row, user, counts[row.ID], core.RequestLanguage(r))
		if _, known := counts[row.ID]; !known {
			view.OpenCount = nil
		}
		views = append(views, view)
	}

	core.JSON(w, 200, map[string]any{"strategies": views, "canImport": s.canImport(core.UserFrom(r.Context()))})
}
func (s *Service) find(w http.ResponseWriter, r *http.Request) (Strategy, bool) {
	user := core.UserFrom(r.Context())
	row, err := s.store.FindVisible(r.Context(), r.PathValue("slug"), user, s.siteOwner(user))
	if err != nil {
		s.unavailable(w, r)
		return Strategy{}, false
	}
	if row != nil && s.visible(*row, user) {
		return *row, true
	}

	core.JSON(w, 404, map[string]any{"code": "STRATEGY_NOT_FOUND", "error": core.RequestLanguage(r).Text("策略不存在。", "Strategy not found.")})
	return Strategy{}, false
}
func (s *Service) detail(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	row, ok := s.find(w, r)
	if !ok {
		return
	}
	signals, err := s.store.Signals(r.Context(), row.ID, false)
	if err != nil {
		s.unavailable(w, r)
		return
	}
	// The detail contract shows only the newest 500 in-play rows. Tracking and
	// detail counts still use the complete pending/open set below.
	active, err := s.store.DisplayActive(r.Context(), row.ID)
	if err != nil {
		s.unavailable(w, r)
		return
	}
	tracked, err := s.store.Signals(r.Context(), row.ID, true)
	if err != nil {
		s.unavailable(w, r)
		return
	}
	candidates, candidateErr := s.candidates(r.Context())
	if candidateErr != nil {
		candidates = []string{}
	}
	followed := []string{}
	for _, sig := range tracked {
		followed = append(followed, sig.Symbol)
	}
	views := []signalView{}
	for _, sig := range append(active, signals...) {
		views = append(views, signalView{sig.Symbol, sig.Direction, sig.SignalAt, sig.Status, sig.ReferencePrice, sig.EntryAt, sig.EntryPrice, sig.StopPrice, sig.TargetPrice, sig.ExitAt, sig.ExitPrice, sig.Status == "pending"})
	}
	rules := Describe(row.Definition)
	if rules == nil {
		rules = []Rule{}
	}
	core.JSON(w, 200, struct {
		strategyView
		Rules         []Rule       `json:"rules"`
		UniverseCount int          `json:"universeCount"`
		Signals       []signalView `json:"signals"`
	}{s.view(row, core.UserFrom(r.Context()), countOpen(tracked), core.RequestLanguage(r)), rules, len(universe(candidates, followed)), views})
}
func (s *Service) patch(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	row, ok := s.find(w, r)
	if !ok {
		return
	}
	if !s.canEdit(row, core.UserFrom(r.Context())) {
		core.JSON(w, 403, map[string]any{"code": "STRATEGY_FORBIDDEN", "error": core.RequestLanguage(r).Text("仅所有者可以修改策略。", "Only the workspace owner can edit strategies.")})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	raw, err := io.ReadAll(r.Body)
	var body struct {
		Lang       string  `json:"lang"`
		Visibility *string `json:"visibility"`
		Status     *string `json:"status"`
	}
	invalid := func() {
		core.JSON(w, 400, map[string]any{"code": "INVALID_STRATEGY_UPDATE", "error": core.RequestLanguage(r).Text("策略修改无效。", "Invalid strategy update.")})
	}
	if err != nil || rejectDuplicateKeys(raw) != nil {
		invalid()
		return
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var fields map[string]json.RawMessage
	decodeErr := dec.Decode(&body)
	r = core.WithRequestLanguage(r, body.Lang)
	if decodeErr != nil || dec.Decode(new(any)) != io.EOF || json.Unmarshal(raw, &fields) != nil {
		invalid()
		return
	}
	delete(fields, "lang")
	if len(fields) != 1 {
		invalid()
		return
	}
	switch {
	case fields["visibility"] != nil && body.Visibility != nil && (*body.Visibility == "public" || *body.Visibility == "private"):
		err = s.store.Visibility(r.Context(), row.ID, *body.Visibility)
		row.Visibility = *body.Visibility
	case fields["status"] != nil && body.Status != nil && *body.Status == "active" && row.Status == "draft":
		err = s.store.Activate(r.Context(), row.ID)
		row.Status = "active"
	default:
		invalid()
		return
	}
	if errors.Is(err, ErrNotDraft) {
		invalid()
		return
	}
	if err != nil {
		s.unavailable(w, r)
		return
	}
	active, err := s.store.Signals(r.Context(), row.ID, true)
	if err != nil {
		s.unavailable(w, r)
		return
	}
	core.JSON(w, 200, s.view(row, core.UserFrom(r.Context()), countOpen(active), core.RequestLanguage(r)))
}
