package market

import (
	"context"
	"kairotrade/internal/core"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AgentRecord is one normalised row from a prediction market or an AI trading arena.
type AgentRecord struct {
	Source     string   `json:"source"`
	Agent      string   `json:"agent"`
	Model      *string  `json:"model,omitempty"`
	Symbol     *string  `json:"symbol,omitempty"`
	Direction  *string  `json:"direction,omitempty"`
	Since      *string  `json:"since,omitempty"`
	PnL        *float64 `json:"pnl,omitempty"`
	Score      *float64 `json:"score,omitempty"`
	Text       *string  `json:"text,omitempty"`
	URL        string   `json:"url,omitempty"`
	ObservedAt string   `json:"observedAt"`
	ID         string   `json:"id"`
}

type agentParsed struct {
	Records    []AgentRecord
	SourceRows int
}

type agentSource struct {
	ID        string
	PageURL   string
	FetchURLs []string
	Host      string
	Cadence   time.Duration
	Accept    string
	MaxBytes  int64
	Keep      int
	Enabled   func(*Service) bool
	Parse     func(raws [][]byte, at time.Time) (agentParsed, error)
}

type agentSnapshot struct {
	At         int64         `json:"at"`
	SnapshotID string        `json:"snapshotId"`
	Records    []AgentRecord `json:"records"`
	SourceRows int           `json:"sourceRows"`
}

type agentState struct {
	Code          string `json:"code,omitempty"`
	NextAttemptAt int64  `json:"nextAttemptAt"`
	Failures      int    `json:"failures"`
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"lastModified,omitempty"`
}

const agentJSONBytes = 4 << 20

func always(*Service) bool { return true }

var quiverAIURLs = []string{"https://www.quiverquant.com/strategies/s/Claude%20-%20Standard/", "https://www.quiverquant.com/strategies/s/Claude%20-%20Quiver%20Enhanced/", "https://www.quiverquant.com/strategies/s/ChatGPT%20-%20Standard/", "https://www.quiverquant.com/strategies/s/ChatGPT%20-%20Quiver%20Enhanced/"}

var agentSources = []agentSource{
	{ID: "kalshi-fed", PageURL: "https://kalshi.com/markets/kxfeddecision", FetchURLs: []string{"https://api.elections.kalshi.com/trade-api/v2/events?series_ticker=KXFEDDECISION&status=open&with_nested_markets=true&limit=3"}, Host: "kalshi", Cadence: 12 * time.Hour, Accept: "application/json", MaxBytes: agentJSONBytes, Keep: 15, Enabled: always, Parse: kalshiParser("kalshi-fed", "https://kalshi.com/markets/kxfeddecision", 3, 5)},
	{ID: "kalshi-cpi", PageURL: "https://kalshi.com/markets/kxcpi", FetchURLs: []string{"https://api.elections.kalshi.com/trade-api/v2/events?series_ticker=KXCPI&status=open&with_nested_markets=true&limit=3"}, Host: "kalshi", Cadence: 12 * time.Hour, Accept: "application/json", MaxBytes: agentJSONBytes, Keep: 12, Enabled: always, Parse: kalshiParser("kalshi-cpi", "https://kalshi.com/markets/kxcpi", 1, 12)},
	{ID: "polymarket-fed", PageURL: "https://polymarket.com/event/how-many-fed-rate-cuts-in-2026", FetchURLs: []string{"https://gamma-api.polymarket.com/events?tag_slug=fed-rates&closed=false&limit=5"}, Host: "polymarket", Cadence: 12 * time.Hour, Accept: "application/json", MaxBytes: agentJSONBytes, Keep: 40, Enabled: always, Parse: parsePolymarket},
	{ID: "quiver-ai", PageURL: "https://www.quiverquant.com/strategies/", FetchURLs: quiverAIURLs, Host: "quiver", Cadence: 24 * time.Hour, Accept: "text/html", MaxBytes: maxHTMLBytes, Keep: 40, Enabled: always, Parse: parseQuiverAI},
	{ID: "stocktwits", PageURL: "https://stocktwits.com/sentiment/trending", FetchURLs: []string{"https://api.stocktwits.com/api/2/trending/symbols.json"}, Host: "stocktwits", Cadence: 12 * time.Hour, Accept: "application/json", MaxBytes: agentJSONBytes, Keep: 10, Enabled: always, Parse: parseStocktwits},
	{ID: "ai4trade", PageURL: "https://ai4trade.ai", FetchURLs: []string{"https://ai4trade.ai/api/profit/history?limit=20&offset=0&include_history=false"}, Host: "ai4trade", Cadence: 24 * time.Hour, Accept: "application/json", MaxBytes: agentJSONBytes, Keep: 20, Enabled: always, Parse: parseAI4Trade},
}

func agentSourceByID(id string) (agentSource, bool) {
	for _, src := range agentSources {
		if src.ID == id {
			return src, true
		}
	}
	return agentSource{}, false
}

func agentDataKey(id string) string  { return "agentwatch:v1:data:" + id }
func agentStateKey(id string) string { return "agentwatch:v1:state:" + id }
func agentHostCooldownKey(host string) string {
	if host == "quiver" {
		return hostKey
	}
	return "agentwatch:v1:host-cooldown:" + host
}

// quiver-ai shares the disclosure pacing key so it never runs alongside the disclosure pages.
func agentPacingKey(host string) string {
	if host == "quiver" {
		return "quiver:host:request"
	}
	return "agentwatch:host:" + host + ":request"
}

var agentMessages = func() map[string]core.Bilingual {
	out := map[string]core.Bilingual{"SOURCE_DISABLED": core.Copy("未启用。", "Not enabled.")}
	for k, v := range disclosureMessages {
		out[k] = v
	}
	return out
}()

type agentLoad struct {
	saved  *agentSnapshot
	state  agentState
	code   string
	cached bool
	next   int64
}

func (s *Service) agentCached(ctx context.Context, id string) (*agentSnapshot, agentState) {
	var saved agentSnapshot
	var state agentState
	ok, _ := s.store().Get(ctx, agentDataKey(id), &saved)
	_, _ = s.store().Get(ctx, agentStateKey(id), &state)
	if !ok {
		return nil, state
	}
	return &saved, state
}

// fetchAgentWatch mirrors fetchDisclosure: lock, cooldown, host pacing, conditional GET, parse, save.
func (s *Service) fetchAgentWatch(ctx context.Context, src agentSource) (out agentLoad) {
	out.saved, out.state = s.agentCached(ctx, src.ID)
	if !src.Enabled(s) {
		out.code = "SOURCE_DISABLED"
		return
	}
	lock := "agentwatch:load:" + src.ID
	token, acquired, e := s.store().Acquire(ctx, lock, 50*time.Second)
	if e != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	if !acquired {
		out.code, out.next = "SOURCE_BUSY", s.now().Add(10*time.Second).UnixMilli()
		return
	}
	defer s.store().Release(context.WithoutCancel(ctx), lock, token)
	out.saved, out.state = s.agentCached(ctx, src.ID)
	now := s.now().UnixMilli()
	ttl := disclosureRefreshCooldown
	if out.saved != nil && now-out.saved.At < ttl.Milliseconds() && out.state.Code == "" {
		out.cached = true
		return
	}
	var host agentState
	_, _ = s.store().Get(ctx, agentHostCooldownKey(src.Host), &host)
	if host.NextAttemptAt > now {
		out.state, out.code = host, host.Code
		return
	}
	if out.state.NextAttemptAt > now {
		out.code = out.state.Code
		if out.code == "" {
			out.code = "SOURCE_COOLDOWN"
		}
		return
	}
	_, slot, e := s.store().Acquire(ctx, agentPacingKey(src.Host), time.Minute)
	if e != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	if !slot {
		out.code, out.next = "SOURCE_COOLDOWN", s.now().Add(time.Minute).UnixMilli()
		return
	}
	out.state.NextAttemptAt = now + ttl.Milliseconds()
	if s.store().Set(ctx, agentStateKey(src.ID), out.state, retention) != nil {
		out.code = "CACHE_UNAVAILABLE"
		return
	}
	// shortcut: conditional headers only for single-URL sources; multi-URL sources refetch every slot.
	conditional := len(src.FetchURLs) == 1 && out.saved != nil
	raws := make([][]byte, 0, len(src.FetchURLs))
	code, retry, notModified := "", time.Duration(0), false
	var etag, modified string
	for _, target := range src.FetchURLs {
		var raw []byte
		raw, code, retry, notModified, etag, modified = s.agentGet(ctx, src, target, conditional, out.state)
		if code != "" || notModified {
			break
		}
		raws = append(raws, raw)
	}
	at := s.now()
	if code == "" && notModified {
		out.saved.At, out.cached = at.UnixMilli(), true
		if etag == "" {
			etag = out.state.ETag
		}
		if modified == "" {
			modified = out.state.LastModified
		}
	} else if code == "" {
		parsed, parseErr := src.Parse(raws, at)
		if parseErr != nil {
			code = parseErr.Error()
		} else {
			records := parsed.Records
			if len(records) > src.Keep {
				records = records[:src.Keep]
			}
			out.saved = &agentSnapshot{At: at.UnixMilli(), SnapshotID: src.ID + ":" + strconv.FormatInt(at.UTC().Truncate(src.Cadence).UnixMilli(), 10), Records: records, SourceRows: parsed.SourceRows}
		}
	}
	if code == "" {
		out.state = agentState{NextAttemptAt: s.now().Add(ttl).UnixMilli()}
		if len(src.FetchURLs) == 1 {
			out.state.ETag, out.state.LastModified = etag, modified
		}
		if s.store().Set(ctx, agentDataKey(src.ID), out.saved, retention) != nil || s.store().Set(ctx, agentStateKey(src.ID), out.state, retention) != nil {
			out.code = "CACHE_UNAVAILABLE"
		}
		return
	}
	failures := min(out.state.Failures+1, 8)
	delay := time.Duration(math.Min(300*math.Pow(2, float64(failures-1)), 3600)) * time.Second
	if code == "SOURCE_ACCESS_REQUIRED" {
		delay = 6 * time.Hour
	} else if code == "SOURCE_RATE_LIMITED" {
		delay = time.Hour
	}
	delay = max(delay, retry)
	out.state.Failures, out.state.Code, out.state.NextAttemptAt = failures, code, s.now().Add(delay).UnixMilli()
	if code == "SOURCE_ACCESS_REQUIRED" || code == "SOURCE_RATE_LIMITED" {
		if s.store().Set(ctx, agentHostCooldownKey(src.Host), agentState{Code: code, NextAttemptAt: out.state.NextAttemptAt}, delay) != nil {
			out.code = "CACHE_UNAVAILABLE"
			return
		}
	}
	if s.store().Set(ctx, agentStateKey(src.ID), out.state, max(retention, delay)) != nil {
		out.code = "CACHE_UNAVAILABLE"
	} else {
		out.code = code
	}
	return
}

// agentGet performs one bounded GET: 20 s timeout, no redirects, src.MaxBytes.
func (s *Service) agentGet(ctx context.Context, src agentSource, target string, conditional bool, state agentState) (raw []byte, code string, retry time.Duration, notModified bool, etag, modified string) {
	requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request, e := http.NewRequestWithContext(requestCtx, http.MethodGet, target, nil)
	if e != nil {
		return nil, "SOURCE_UNAVAILABLE", 0, false, "", ""
	}
	request.Header.Set("Accept", src.Accept)
	request.Header.Set("User-Agent", "KairoTradeDesk/1.0 (public-page research)")
	if conditional {
		if state.ETag != "" {
			request.Header.Set("If-None-Match", state.ETag)
		}
		if state.LastModified != "" {
			request.Header.Set("If-Modified-Since", state.LastModified)
		}
	}
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, e := client.Do(request)
	if e != nil {
		if requestCtx.Err() != nil {
			return nil, "SOURCE_TIMEOUT", 0, false, "", ""
		}
		return nil, "SOURCE_UNAVAILABLE", 0, false, "", ""
	}
	defer response.Body.Close()
	if header := response.Header.Get("Retry-After"); header != "" {
		if seconds, e := strconv.ParseFloat(header, 64); e == nil && !math.IsInf(seconds, 0) && seconds >= 0 {
			retry = time.Duration(math.Min(seconds, float64((365*24*time.Hour)/time.Second))) * time.Second
		} else if date, e := http.ParseTime(header); e == nil && date.After(s.now()) {
			retry = date.Sub(s.now())
		}
	}
	etag, modified = response.Header.Get("ETag"), response.Header.Get("Last-Modified")
	switch {
	case response.StatusCode == 304 && conditional:
		return nil, "", retry, true, etag, modified
	case response.StatusCode == 401 || response.StatusCode == 403:
		return nil, "SOURCE_ACCESS_REQUIRED", retry, false, "", ""
	case response.StatusCode == 429:
		return nil, "SOURCE_RATE_LIMITED", retry, false, "", ""
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return nil, "SOURCE_UNAVAILABLE", retry, false, "", ""
	case response.ContentLength > src.MaxBytes:
		return nil, "SOURCE_TOO_LARGE", retry, false, "", ""
	}
	raw, e = readLimited(response.Body, src.MaxBytes)
	switch {
	case e == nil:
		return raw, "", retry, false, etag, modified
	case requestCtx.Err() != nil:
		return nil, "SOURCE_TIMEOUT", retry, false, "", ""
	case e.Error() == "SOURCE_TOO_LARGE":
		return nil, "SOURCE_TOO_LARGE", retry, false, "", ""
	}
	return nil, "SOURCE_UNAVAILABLE", retry, false, "", ""
}

// getAgentWatch returns the cached snapshot; refresh=true is the owner/scheduler path.
func (s *Service) getAgentWatch(ctx context.Context, src agentSource, refresh bool) agentLoad {
	saved, state := s.agentCached(ctx, src.ID)
	load := agentLoad{saved: saved, state: state, cached: saved != nil}
	if !src.Enabled(s) {
		load.code = "SOURCE_DISABLED"
		return load
	}
	var host agentState
	_, _ = s.store().Get(ctx, agentHostCooldownKey(src.Host), &host)
	if host.NextAttemptAt > load.state.NextAttemptAt {
		load.state = host
	}
	if !refresh {
		load.code = load.state.Code
		return load
	}
	if saved != nil && load.state.NextAttemptAt > s.now().UnixMilli() {
		if load.state.Code == "" && s.now().UnixMilli()-saved.At < src.Cadence.Milliseconds() {
			return load
		}
		load.code = load.state.Code
		if load.code == "" {
			load.code = "SOURCE_COOLDOWN"
		}
		return load
	}
	return s.fetchAgentWatch(ctx, src)
}

func (s *Service) agentStale(src agentSource, saved *agentSnapshot) bool {
	return saved != nil && s.now().UnixMilli()-saved.At > (src.Cadence+time.Hour).Milliseconds()
}

func (s *Service) agentHeader(src agentSource, load agentLoad, lang core.Language) M {
	out := M{"source": src.ID, "label": agentSourceLabels[src.ID].Text(lang), "enabled": src.Enabled(s), "snapshotId": nil, "observedAt": nil, "stale": s.agentStale(src, load.saved), "code": load.code, "message": agentMessages[load.code].Text(lang), "count": 0}
	if load.saved != nil {
		out["snapshotId"], out["observedAt"], out["count"] = load.saved.SnapshotID, iso(time.UnixMilli(load.saved.At)), len(load.saved.Records)
	}
	return out
}

func publicAgentRecords(records []AgentRecord) []AgentRecord {
	public := make([]AgentRecord, len(records))
	copy(public, records)
	for i := range public {
		public[i].URL = ""
		public[i].Model = nil
	}
	return public
}

func (s *Service) agentDetail(src agentSource, load agentLoad, symbol string, lang core.Language) M {
	out := s.agentHeader(src, load, lang)
	records := []AgentRecord{}
	if load.saved != nil {
		for _, r := range load.saved.Records {
			if symbol == "" || (r.Symbol != nil && strings.EqualFold(*r.Symbol, symbol)) {
				records = append(records, r)
			}
		}
	}
	out["count"] = len(records)
	if len(records) > 50 {
		records = records[:50]
	}
	out["records"] = publicAgentRecords(records)
	next := max(load.state.NextAttemptAt, load.next)
	if next <= s.now().UnixMilli() && load.saved != nil && load.code == "" {
		next = time.UnixMilli(load.saved.At).UTC().Truncate(src.Cadence).Add(src.Cadence).UnixMilli()
	}
	out["nextRefreshAt"] = nil
	if next > s.now().UnixMilli() {
		out["nextRefreshAt"] = iso(time.UnixMilli(next))
	}
	return out
}

func (s *Service) owner(user core.User) bool { return s.app.IsOwner(user) }

var agentSymbolRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,119}$`)

func (s *Service) agentWatch(w http.ResponseWriter, r *http.Request) {
	lang := core.RequestLanguage(r)
	id, a := query(r, "source", "")
	symbol, b := query(r, "symbol", "")
	refresh, c := query(r, "refresh", "0")
	w.Header().Set("Cache-Control", "private, no-store")
	if !a || !b || !c || (refresh != "0" && refresh != "1") || (symbol != "" && !agentSymbolRE.MatchString(symbol)) {
		errJSON(w, 400, core.RequestLanguage(r).Text("查询参数不正确。", "Invalid query."))
		return
	}
	if id == "" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			errJSON(w, 400, core.RequestLanguage(r).Text("请选择来源。", "Choose a source."))
			return
		}
		sources := make([]M, 0, len(agentSources))
		for _, src := range agentSources {
			load := s.getAgentWatch(r.Context(), src, false)
			card := s.agentHeader(src, load, lang)
			top := []AgentRecord{}
			if load.saved != nil {
				top = load.saved.Records[:min(3, len(load.saved.Records))]
			}
			card["top"] = publicAgentRecords(top)
			sources = append(sources, card)
		}
		core.JSON(w, 200, M{"sources": sources})
		return
	}
	src, ok := agentSourceByID(id)
	if !ok {
		errJSON(w, 400, core.RequestLanguage(r).Text("请选择有效的来源。", "Choose a supported source."))
		return
	}
	post := r.Method == http.MethodPost
	if refresh == "1" && !post {
		core.JSON(w, 403, M{"code": "AGENT_WATCH_OWNER_ONLY", "error": core.RequestLanguage(r).Text("请使用管理员刷新入口。", "Use the administrator refresh action.")})
		return
	}
	if post && refresh != "1" {
		errJSON(w, 400, core.RequestLanguage(r).Text("刷新参数不正确。", "Invalid refresh request."))
		return
	}
	if post && !s.owner(core.UserFrom(r.Context())) {
		core.JSON(w, 403, M{"code": "AGENT_WATCH_OWNER_ONLY", "error": core.RequestLanguage(r).Text("仅负责人可以刷新。", "Only the workspace owner can refresh this data.")})
		return
	}
	core.JSON(w, 200, s.agentDetail(src, s.getAgentWatch(r.Context(), src, post), symbol, lang))
}
