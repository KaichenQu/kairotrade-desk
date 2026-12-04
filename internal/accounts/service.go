package accounts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kairotrade/internal/core"
)

type Service struct {
	app            *core.App
	mu             sync.Mutex
	ownerID        string // resolved from OWNER_EMAIL; guarded by mu
	analysing      bool   // a sentiment analysis is running; guarded by mu
	now            func() time.Time
	sessions       map[string]ownerSession
	aggregates     map[string]*aggregateState
	attempts       map[string]*aggregateAttempt
	mcp            map[string]*mcpEntry
	pending        map[string]*mcpEntry
	discovery      map[string]any
	redeemAttempts map[string]redeemAttempt
	afdianAttempts map[string]redeemAttempt
	// plaidOrphans is memory-only: a restart during the ~3-minute retry window
	// loses them (accepted; deploys restart the process).
	plaidOrphans   []plaidOrphan
	orphanCleaning bool // a prune retry of plaidOrphans is in flight
}

func New(a *core.App) *Service {
	if a.Client == nil {
		a.Client = &http.Client{Timeout: 60 * time.Second}
	}
	s := &Service{app: a, now: time.Now, sessions: map[string]ownerSession{}, aggregates: map[string]*aggregateState{}, attempts: map[string]*aggregateAttempt{}, mcp: map[string]*mcpEntry{}, pending: map[string]*mcpEntry{}}
	mode := "code_auto_reply"
	if strings.TrimSpace(a.Get("AFDIAN_PLAN_MAP", "")) != "" {
		mode = "direct_email"
	}
	core.Logger(a).Info("afdian_delivery_mode", "mode", mode)
	a.ReserveCredits = s.reserveCredits
	a.StartCredits = s.startCredits
	a.FinishCredits = s.finishCredits
	a.FinishMeteredCredits = s.finishMeteredCredits
	a.HistoryBlock = s.historyBlock
	a.CurrentPlan = s.currentPlan
	a.ReservePlanStrong = s.reservePlanStrong
	a.ReleasePlanStrong = s.releasePlanStrong
	return s
}
func (s *Service) Register(m *http.ServeMux) {
	m.HandleFunc("GET /api/credits", s.credits)
	m.HandleFunc("GET /api/packs", s.packs)
	m.HandleFunc("POST /api/redeem", s.redeem)
	m.HandleFunc("/api/admin/redemption-codes", s.createCodes)
	m.HandleFunc("POST /api/checkout", s.checkout)
	m.HandleFunc("POST /api/stripe/webhook", s.webhook)
	m.HandleFunc("POST /api/afdian/webhook", s.afdianWebhook)
	m.HandleFunc("GET /api/journal", s.listJournal)
	m.HandleFunc("POST /api/journal", s.createJournal)
	m.HandleFunc("DELETE /api/journal/{id}", s.deleteJournal)
	m.HandleFunc("GET /api/journal/stats", s.journalStats)
	m.HandleFunc("GET /api/notes", s.listNotes)
	m.HandleFunc("POST /api/notes/import", s.importNotes)
	m.HandleFunc("DELETE /api/notes/{id}", s.deleteNote)
	m.HandleFunc("GET /api/sentiment/targets", s.sentimentTargets)
	m.HandleFunc("POST /api/sentiment/ingest", s.sentimentIngest)
	m.HandleFunc("GET /api/sentiment", s.sharedSentiment)
	s.registerConnections(m)
}
func fail(w http.ResponseWriter, status int, msg string) {
	core.JSON(w, status, map[string]any{"error": msg})
}
func coded(w http.ResponseWriter, status int, msg, code string) {
	core.JSON(w, status, map[string]any{"error": msg, "code": code})
}
func (s *Service) user(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := core.UserFrom(r.Context()).ID
	if id == "" {
		fail(w, 401, core.RequestLanguage(r).Text("请先登录。", "Not authenticated"))
		return "", false
	}
	if !s.enabled() {
		core.Logger(s.app).Warn("auth_unavailable", "cause", "accounts_store_unconfigured")
		coded(w, 503, core.RequestLanguage(r).Text("登录暂不可用。", "Sign-in is temporarily unavailable."), "AUTH_NOT_CONFIGURED")
		return "", false
	}
	return id, true
}
func (s *Service) enabled() bool {
	return s.app.Get("SUPABASE_URL", "") != "" && s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "") != ""
}
func (s *Service) sbHeaders() map[string]string {
	key := s.app.Get("SUPABASE_SERVICE_ROLE_KEY", "")
	return map[string]string{"Content-Type": "application/json", "apikey": key, "Authorization": "Bearer " + key}
}
func (s *Service) sb(ctx context.Context, method, path string, body any, prefer string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out any
	h := s.sbHeaders()
	if prefer != "" {
		h["Prefer"] = prefer
	}
	_, err := core.FetchJSON(ctx, s.app.Client, method, strings.TrimRight(s.app.Get("SUPABASE_URL", ""), "/")+"/rest/v1/"+path, h, body, &out)
	if err != nil && errors.Is(err, io.EOF) {
		err = nil
	}
	return out, err
}
func (s *Service) rpc(ctx context.Context, name string, args any) (any, error) {
	return s.sb(ctx, "POST", "rpc/"+name, args, "")
}
func (s *Service) insert(ctx context.Context, table string, row any) error {
	_, err := s.sb(ctx, "POST", table, row, "return=minimal")
	return err
}
func (s *Service) integer(k string, n int) int {
	v, e := strconv.Atoi(s.app.Get(k, strconv.Itoa(n)))
	if e != nil {
		return n
	}
	return v
}
func (s *Service) decimal(k string, n float64) float64 {
	v, e := strconv.ParseFloat(s.app.Get(k, fmt.Sprint(n)), 64)
	if e != nil {
		return n
	}
	return v
}
func query(v map[string]string) string {
	q := url.Values{}
	for k, x := range v {
		q.Set(k, x)
	}
	return q.Encode()
}
func first(v any) map[string]any {
	a := core.Array(v)
	if len(a) > 0 {
		return core.Object(a[0])
	}
	return core.Object(v)
}
func randomHex(n int) string {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func newOperationID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6], raw[8] = (raw[6]&15)|64, (raw[8]&63)|128
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:]), nil
}
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
func clampLimit(raw string) int {
	n, _ := strconv.Atoi(raw)
	if n == 0 {
		n = 50
	}
	return max(1, min(200, n))
}

// pageParams reads limit and offset from the query string; the handler fetches limit+1 rows for trimPage.
func pageParams(r *http.Request) (limit, offset int) {
	limit = clampLimit(r.URL.Query().Get("limit"))
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || offset < 0 || offset > 1000000 {
		offset = 0
	}
	return limit, offset
}

func trimPage(rows []any, limit int) ([]any, bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}
