package accounts

import (
	"errors"
	"net/http"
	"time"

	"kairotrade/internal/core"
)

const (
	aggregateAttemptLifetime = 10 * time.Minute
	aggregateStateLifetime   = 24 * time.Hour
	aggregateStateCapacity   = 1000
)

type broker struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"-"`
}

var brokers = []broker{{"robinhood", "Robinhood", "ROBINHOOD"}, {"webull", "Webull", "WEBULL"}, {"fidelity", "Fidelity", "FIDELITY"}, {"schwab", "Charles Schwab", "SCHWAB"}, {"ibkr", "Interactive Brokers", "INTERACTIVE-BROKERS-FLEX"}, {"etrade", "E*TRADE", "ETRADE"}, {"vanguard", "Vanguard", "VANGUARD"}, {"tastytrade", "tastytrade", "TASTYTRADE"}, {"alpaca", "Alpaca", "ALPACA"}}

func findBroker(id string) *broker {
	for _, b := range brokers {
		if b.ID == id {
			return &b
		}
	}
	return nil
}

type brokerState struct {
	Status authState
	Count  int
}

// aggregateTokens is a stored SnapTrade grant; plaidItem a stored Plaid item.
// Both stay in server memory and never appear in a response.
type aggregateTokens struct {
	access, refresh string
	expires         time.Time
}
type plaidItem struct{ itemID string }

// aggregateState is one owner's state with one aggregator. generation changes
// on every start and disconnect, so a slower request from an older attempt
// can never overwrite newer state.
type aggregateState struct {
	generation string
	items      map[string]plaidItem
	statuses   map[string]brokerState
	checked    string
	expires    time.Time
	tokens     *aggregateTokens
}
type aggregateAttempt struct {
	provider, owner                                         string
	broker                                                  broker
	generation, verifier, binding, institutionID, linkToken string
	expires                                                 time.Time
}

// startAttempt is what the shared start step hands to a flow's start.
type startAttempt struct {
	st      *aggregateState
	attempt *aggregateAttempt
	id      string
}

// revocation is the stored grant a flow's revoke must withdraw upstream.
type revocation struct {
	generation string
	tokens     *aggregateTokens
	items      map[string]plaidItem
}

func (s *Service) aggregateReady(provider string) bool {
	if !s.settings().valid {
		return false
	}
	if p := aggregator(provider); p != nil {
		return p.agg.ready(s)
	}
	return false
}

func (s *Service) stateFor(owner, provider string) (*aggregateState, error) {
	key := owner + ":" + provider
	if st := s.aggregates[key]; st != nil {
		return st, nil
	}
	if len(s.aggregates) >= aggregateStateCapacity {
		return nil, errors.New("capacity reached")
	}
	st := &aggregateState{generation: randomHex(32), items: map[string]plaidItem{}, statuses: map[string]brokerState{}, expires: s.now().Add(aggregateStateLifetime)}
	s.aggregates[key] = st
	return st, nil
}

// settleAbandoned resolves the row of an attempt that ended without a result:
// back to connected when an older item still stands, otherwise disconnected.
func (s *Service) settleAbandoned(a *aggregateAttempt) {
	if p := aggregator(a.provider); p == nil || !p.agg.settlesAbandoned {
		return
	}
	st := s.aggregates[a.owner+":"+a.provider]
	if st == nil || st.generation != a.generation {
		return
	}
	ev, count := eventAbandoned, 0
	if _, ok := st.items[a.broker.ID]; ok {
		ev, count = eventRestored, 1
	}
	if status, ok := advance(st.statuses[a.broker.ID].Status, ev); ok {
		st.statuses[a.broker.ID] = brokerState{status, count}
	}
}

func (s *Service) discardAttempts(owner, provider string) {
	for id, a := range s.attempts {
		if a.owner == owner && a.provider == provider {
			delete(s.attempts, id)
			s.settleAbandoned(a)
		}
	}
}

// applyCurrent moves one broker row, unless a newer start or a disconnect has
// replaced the attempt's generation meanwhile.
func (s *Service) applyCurrent(st *aggregateState, generation, broker string, ev authEvent) {
	s.mu.Lock()
	if st.generation == generation {
		st.statuses[broker] = brokerState{stateAfter(st.statuses[broker].Status, ev), 0}
	}
	s.mu.Unlock()
}

func (s *Service) startUnavailable(w http.ResponseWriter, r *http.Request, a startAttempt) {
	s.applyCurrent(a.st, a.attempt.generation, a.attempt.broker.ID, eventFailed)
	coded(w, 502, core.RequestLanguage(r).Text("暂时无法打开授权服务，请稍后重试。", "Authorization is temporarily unavailable. Please try again later."), "PROVIDER_UNAVAILABLE")
}

func (s *Service) snapshot(provider string, st *aggregateState) map[string]any {
	p := aggregator(provider)
	ready := s.aggregateReady(provider)
	rows := []any{}
	top := stateDisconnected
	if !ready {
		top = stateUnconfigured
	}
	expired := p.agg.grantExpires && st != nil && st.tokens != nil && !st.tokens.expires.After(s.now())
	for _, b := range brokers {
		bs := brokerState{stateDisconnected, 0}
		if st != nil {
			if v, ok := st.statuses[b.ID]; ok {
				bs = v
			}
		}
		if !ready {
			bs = brokerState{stateUnconfigured, 0}
		} else if expired {
			bs = brokerState{stateAfter(bs.Status, eventNeedsReconnect), 0}
		}
		if ready && bs.Status == stateConnected {
			top = stateConnected
		} else if ready && bs.Status == stateAwaitingConnection && top != stateConnected {
			top = stateAwaitingConnection
		}
		rows = append(rows, map[string]any{"id": b.ID, "name": b.Name, "status": bs.Status, "connectionCount": bs.Count})
	}
	var checked any
	if st != nil && st.checked != "" {
		checked = st.checked
	}
	out := map[string]any{"provider": provider, "configured": ready, "status": top, "checkedAt": checked, "brokers": rows}
	if p.agg.manageURL != "" && st != nil && st.tokens != nil {
		out["manageUrl"] = p.agg.manageURL
	}
	return out
}

func (s *Service) providers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rows := []any{}
	ids := []string{}
	for _, b := range brokers {
		ids = append(ids, b.ID)
	}
	for _, p := range aggregators() {
		ready := s.aggregateReady(p.id)
		status := "unconfigured"
		if ready {
			status = "ready"
		}
		rows = append(rows, map[string]any{"id": p.id, "name": p.name, "configured": ready, "mode": p.agg.mode, "status": status, "brokers": ids})
	}
	core.JSON(w, 200, map[string]any{"providers": rows, "brokers": brokers, "storage": "server-memory"})
}

func providerParam(w http.ResponseWriter, r *http.Request) string {
	p := r.PathValue("provider")
	if aggregator(p) == nil {
		fail(w, 404, core.RequestLanguage(r).Text("不支持此连接服务。", "This connection service is unsupported."))
		return ""
	}
	return p
}

func (s *Service) aggregateStatus(w http.ResponseWriter, r *http.Request) {
	p := providerParam(w, r)
	if p == "" {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	owner, _ := s.owner(w, r, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	core.JSON(w, 200, authorizationOnly(s.snapshot(p, s.aggregates[owner+":"+p])))
}

func (s *Service) aggregateMutation(w http.ResponseWriter, r *http.Request) string {
	if !s.mutation(w, r) {
		return ""
	}
	owner, _ := s.owner(w, r, true)
	if owner == "" {
		coded(w, 401, core.RequestLanguage(r).Text("请在当前工作台重新发起连接。", "Restart the connection from your current workspace."), "OWNER_REQUIRED")
	}
	return owner
}

// aggregateStart is the start step every aggregator shares: validate, open a
// new generation with the broker row awaiting the user, then hand over to the
// provider's own start.
func (s *Service) aggregateStart(w http.ResponseWriter, r *http.Request) {
	p := providerParam(w, r)
	if p == "" {
		return
	}
	owner := s.aggregateMutation(w, r)
	if owner == "" {
		return
	}
	b, ok := readConnectionBody(w, r)
	r = core.WithRequestLanguage(r, core.String(b["lang"]))
	if !ok {
		return
	}
	broker := findBroker(core.String(b["broker"]))
	if broker == nil {
		coded(w, 400, core.RequestLanguage(r).Text("请选择支持的券商。", "Choose a supported broker."), "INVALID_BROKER")
		return
	}
	if !s.aggregateReady(p) {
		core.Logger(s.app).Warn("broker_connection_unavailable", "cause", "provider_unconfigured", "provider", p)
		coded(w, 503, core.RequestLanguage(r).Text("券商连接暂不可用。", "Broker connections are temporarily unavailable."), "PROVIDER_UNCONFIGURED")
		return
	}
	s.mu.Lock()
	st, e := s.stateFor(owner, p)
	if e != nil {
		s.mu.Unlock()
		coded(w, 502, core.RequestLanguage(r).Text("暂时无法打开授权服务，请稍后重试。", "Authorization is temporarily unavailable. Please try again later."), "PROVIDER_UNAVAILABLE")
		return
	}
	s.discardAttempts(owner, p)
	st.generation = randomHex(32)
	a := &aggregateAttempt{provider: p, owner: owner, broker: *broker, generation: st.generation, expires: s.now().Add(aggregateAttemptLifetime)}
	id := randomHex(32)
	st.statuses[broker.ID] = brokerState{stateAfter(st.statuses[broker.ID].Status, eventAwaitUser), 0}
	s.mu.Unlock()
	aggregator(p).agg.start(s, w, r, startAttempt{st: st, attempt: a, id: id})
}

// aggregateDisconnect withdraws the stored grant upstream first; local state
// is dropped only once the provider confirms.
func (s *Service) aggregateDisconnect(w http.ResponseWriter, r *http.Request) {
	p := providerParam(w, r)
	if p == "" {
		return
	}
	owner := s.aggregateMutation(w, r)
	if owner == "" {
		return
	}
	s.mu.Lock()
	st := s.aggregates[owner+":"+p]
	s.discardAttempts(owner, p)
	if st == nil {
		out := s.snapshot(p, nil)
		s.mu.Unlock()
		core.JSON(w, 200, out)
		return
	}
	st.generation = randomHex(32)
	rev := revocation{generation: st.generation, tokens: st.tokens, items: map[string]plaidItem{}}
	for k, v := range st.items {
		rev.items[k] = v
	}
	s.mu.Unlock()
	if e := aggregator(p).agg.revoke(s, r.Context(), st, rev); e != nil {
		coded(w, 502, core.RequestLanguage(r).Text("授权服务暂时无法确认撤销，请稍后重试。", "We could not confirm that access was revoked. Please try again later."), "DISCONNECT_UNCONFIRMED")
		return
	}
	s.mu.Lock()
	if st.generation == rev.generation {
		delete(s.aggregates, owner+":"+p)
	}
	out := s.snapshot(p, s.aggregates[owner+":"+p])
	s.mu.Unlock()
	core.JSON(w, 200, out)
}
