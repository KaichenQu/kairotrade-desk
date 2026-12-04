package accounts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"kairotrade/internal/core"
)

func (s *Service) plaidReady() bool {
	env := s.app.Get("PLAID_ENV", "sandbox")
	red := s.app.Get("PLAID_REDIRECT_URI", "")
	return (env == "sandbox" || env == "production") && s.app.Get("PLAID_CLIENT_ID", "") != "" && s.app.Get("PLAID_SECRET", "") != "" && (red == "" || s.plaidRedirect() != nil)
}

// plaidRedirect must be the workspace's own /connections page; any other
// configured redirect disables Plaid.
func (s *Service) plaidRedirect() *url.URL {
	st := s.settings()
	u := configuredURL(s.app.Get("PLAID_REDIRECT_URI", ""), st.production)
	if u == nil || origin(u) != origin(st.app) || u.Path != "/connections" {
		return nil
	}
	return u
}

func (s *Service) plaid(ctx context.Context, path string, body any) (map[string]any, error) {
	out, _, e := s.plaidCall(ctx, path, body)
	return out, e
}

// plaidCall is plaid that also returns the HTTP status, 0 without a response.
func (s *Service) plaidCall(ctx context.Context, path string, body any) (map[string]any, int, error) {
	b, e := json.Marshal(body)
	if e != nil {
		return nil, 0, e
	}
	var out map[string]any
	res, e := s.providerRequest(ctx, "POST", "https://"+s.app.Get("PLAID_ENV", "sandbox")+".plaid.com"+path, map[string]string{"Content-Type": "application/json", "PLAID-CLIENT-ID": s.app.Get("PLAID_CLIENT_ID", ""), "PLAID-SECRET": s.app.Get("PLAID_SECRET", "")}, strings.NewReader(string(b)), &out)
	if res == nil {
		return out, 0, e
	}
	return out, res.StatusCode, e
}

// plaidRemove returns Plaid's status for /item/remove, 0 when no response
// arrived; 2xx means the Item is gone.
func (s *Service) plaidRemove(ctx context.Context, access string) int {
	_, status, _ := s.plaidCall(ctx, "/item/remove", map[string]any{"access_token": access})
	return status
}

// plaidOrphan is an exchanged Item whose upstream removal has not succeeded yet.
type plaidOrphan struct {
	key, access, itemID string
	attempts            int
	next                time.Time
}

const plaidRemoveAttempts = 3

// settleOrphan records one removal attempt answered with status and reports
// whether o is still owed a retry; a 4xx other than 408/429 can never
// succeed, so it gives up at once.
func (s *Service) settleOrphan(o *plaidOrphan, status int) bool {
	if status/100 == 2 {
		return false
	}
	o.attempts++
	transient := status == 0 || status == 408 || status == 429 || status >= 500
	if !transient || o.attempts >= plaidRemoveAttempts {
		core.Logger(s.app).Warn("plaid_remove_abandoned", "code", "PLAID_REMOVE_ABANDONED", "item_id", o.itemID, "status", status)
		return false
	}
	o.next = s.now().Add(time.Minute)
	core.Logger(s.app).Warn("plaid_remove_failed", "code", "PLAID_REMOVE_FAILED", "item_id", o.itemID, "status", status)
	return true
}

// retryOrphans attempts each due orphan once outside the lock, then records
// the results; prune set orphanCleaning, so no one else drops orphans meanwhile.
func (s *Service) retryOrphans(due []plaidOrphan) {
	statuses := make([]int, len(due))
	for i, o := range due {
		statuses[i] = s.plaidRemove(context.Background(), o.access)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, o := range due {
		j := slices.IndexFunc(s.plaidOrphans, func(v plaidOrphan) bool { return v.access == o.access })
		if s.settleOrphan(&o, statuses[i]) {
			s.plaidOrphans[j] = o
		} else {
			s.plaidOrphans = slices.Delete(s.plaidOrphans, j, j+1)
		}
	}
	s.orphanCleaning = false
}

var normalizeRE = regexp.MustCompile(`[^a-z0-9]`)

func normalized(v string) string { return normalizeRE.ReplaceAllString(strings.ToLower(v), "") }
func brokerMatches(b broker, name string) bool {
	aliases := map[string][]string{"schwab": {"Charles Schwab", "Schwab"}, "ibkr": {"Interactive Brokers", "IBKR"}, "etrade": {"E*TRADE", "ETrade"}, "fidelity": {"Fidelity", "Fidelity Investments"}, "webull": {"Webull", "Webull US"}, "vanguard": {"Vanguard", "Vanguard US"}}
	a := aliases[b.ID]
	if a == nil {
		a = []string{b.Name}
	}
	for _, v := range a {
		if normalized(v) == normalized(name) {
			return true
		}
	}
	return false
}

// startPlaid finds the broker's institution offering investments, then
// issues a Link token restricted to that product.
func (s *Service) startPlaid(w http.ResponseWriter, r *http.Request, sa startAttempt) {
	a, st := sa.attempt, sa.st
	found, e := s.plaid(r.Context(), "/institutions/search", map[string]any{"query": a.broker.Name, "products": []string{"investments"}, "country_codes": []string{"US"}})
	if e != nil {
		s.startUnavailable(w, r, sa)
		return
	}
	var institution map[string]any
	for _, x := range core.Array(found["institutions"]) {
		v := core.Object(x)
		available := core.String(v["connection_availability"])
		if core.String(v["institution_id"]) != "" && brokerMatches(a.broker, core.String(v["name"])) && has(v["products"], "investments") && (available == "" || available == "SUPPORTED") {
			institution = v
			break
		}
	}
	if institution == nil {
		s.applyCurrent(st, a.generation, a.broker.ID, eventNoInstitution)
		coded(w, 409, core.RequestLanguage(r).Text("该券商暂未向本应用开放 Plaid 投资账户连接，可改用 SnapTrade。", "This broker does not support investment account connections through Plaid. Try SnapTrade."), "INSTITUTION_UNAVAILABLE")
		return
	}
	a.institutionID = core.String(institution["institution_id"])
	body := map[string]any{"user": map[string]any{"client_user_id": sha(a.owner)}, "client_name": "Kairo", "products": []string{"investments"}, "language": "en", "country_codes": []string{"US"}}
	if red := s.plaidRedirect(); red != nil {
		body["redirect_uri"] = red.String()
	}
	result, e := s.plaid(r.Context(), "/link/token/create", body)
	if e != nil || core.String(result["link_token"]) == "" {
		s.startUnavailable(w, r, sa)
		return
	}
	s.mu.Lock()
	if st.generation != a.generation {
		s.mu.Unlock()
		s.startUnavailable(w, r, sa)
		return
	}
	s.attempts[sa.id] = a
	a.linkToken = core.String(result["link_token"])
	s.mu.Unlock()
	core.JSON(w, 200, map[string]any{"provider": a.provider, "broker": a.broker.ID, "attemptId": sa.id, "linkToken": result["link_token"], "redirectSupported": s.plaidRedirect() != nil, "institutionName": institution["name"], "expiresAt": iso(a.expires)})
}

// validPlaidAttempt returns the attempt only for its owner, broker and the
// current generation.
func (s *Service) validPlaidAttempt(owner, broker, id string) (*aggregateAttempt, *aggregateState) {
	s.pruneLocked()
	a := s.attempts[id]
	st := s.aggregates[owner+":plaid"]
	if a == nil || st == nil || a.provider != "plaid" || a.owner != owner || a.broker.ID != broker || a.generation != st.generation {
		return nil, nil
	}
	return a, st
}

func (s *Service) plaidResume(w http.ResponseWriter, r *http.Request) {
	if s.plaidRedirect() == nil {
		core.Logger(s.app).Warn("broker_connection_unavailable", "cause", "plaid_redirect_unconfigured", "provider", "plaid")
		coded(w, 503, core.RequestLanguage(r).Text("券商连接暂不可用。", "Broker connections are temporarily unavailable."), "PROVIDER_UNCONFIGURED")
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
	s.mu.Lock()
	a, _ := s.validPlaidAttempt(owner, core.String(b["broker"]), core.String(b["attemptId"]))
	if a == nil || a.linkToken == "" {
		s.mu.Unlock()
		coded(w, 400, core.RequestLanguage(r).Text("授权会话已失效，请重新连接。", "Your authorization session has expired. Please reconnect."), "INVALID_ATTEMPT")
		return
	}
	linkToken := a.linkToken
	s.mu.Unlock()
	core.JSON(w, 200, map[string]any{"linkToken": linkToken})
}

func (s *Service) plaidCancel(w http.ResponseWriter, r *http.Request) {
	owner := s.aggregateMutation(w, r)
	if owner == "" {
		return
	}
	b, ok := readConnectionBody(w, r)
	r = core.WithRequestLanguage(r, core.String(b["lang"]))
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, st := s.validPlaidAttempt(owner, core.String(b["broker"]), core.String(b["attemptId"]))
	if a == nil {
		coded(w, 400, core.RequestLanguage(r).Text("授权会话已失效，请刷新连接状态。", "Your authorization session has expired. Refresh the connection status."), "INVALID_ATTEMPT")
		return
	}
	delete(s.attempts, core.String(b["attemptId"]))
	s.settleAbandoned(a)
	core.JSON(w, 200, s.snapshot("plaid", st))
}

// plaidComplete exchanges the public token once, proves the item is the
// chosen institution with investments consented, then removes it upstream at
// once; only the status is kept. Every failure removes the new item upstream;
// an Item whose removal fails transiently goes to plaidOrphans for prune to retry.
func (s *Service) plaidComplete(w http.ResponseWriter, r *http.Request) {
	owner := s.aggregateMutation(w, r)
	if owner == "" {
		return
	}
	b, ok := readConnectionBody(w, r)
	r = core.WithRequestLanguage(r, core.String(b["lang"]))
	if !ok {
		return
	}
	pub := core.String(b["publicToken"])
	id := core.String(b["attemptId"])
	broker := core.String(b["broker"])
	if pub == "" || len(pub) > 4096 || id == "" {
		fail(w, 400, core.RequestLanguage(r).Text("授权结果无效，请重新连接。", "Authorization could not be verified. Please reconnect."))
		return
	}
	s.mu.Lock()
	a, st := s.validPlaidAttempt(owner, broker, id)
	if a == nil {
		s.mu.Unlock()
		coded(w, 400, core.RequestLanguage(r).Text("授权会话已失效，请重新连接。", "Your authorization session has expired. Please reconnect."), "INVALID_ATTEMPT")
		return
	}
	delete(s.attempts, id)
	s.mu.Unlock()
	// The attempt is consumed: a browser disconnect must not cancel a call once Plaid may hold an Item.
	ctx := context.WithoutCancel(r.Context())
	access, itemID := "", ""
	// remove reports whether the Item is gone; a transient failure keeps it in
	// plaidOrphans, off the state, so a racing disconnect cannot lose it.
	remove := func() bool {
		o := plaidOrphan{key: owner + ":plaid", access: access, itemID: itemID}
		status := s.plaidRemove(ctx, access)
		access = ""
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.settleOrphan(&o, status) {
			s.plaidOrphans = append(s.plaidOrphans, o)
		}
		return status/100 == 2
	}
	errorResult := func() {
		if access != "" {
			remove()
		}
		s.applyCurrent(st, a.generation, broker, eventFailed)
		coded(w, 502, core.RequestLanguage(r).Text("未能验证此券商的只读投资账户连接，请重新授权。", "We could not verify read-only access to your investment account. Please reconnect."), "CONNECTION_UNVERIFIED")
	}
	tokens, e := s.plaid(ctx, "/item/public_token/exchange", map[string]any{"public_token": pub})
	access = core.String(tokens["access_token"])
	itemID = core.String(tokens["item_id"])
	if e != nil || access == "" || itemID == "" {
		errorResult()
		return
	}
	detail, e := s.plaid(ctx, "/item/get", map[string]any{"access_token": access})
	item := core.Object(detail["item"])
	products := item["products"]
	if products == nil {
		products = item["billed_products"]
	}
	if e != nil || item["item_id"] != itemID || item["institution_id"] != a.institutionID || item["error"] != nil || !has(products, "investments") || (item["consented_products"] != nil && !has(item["consented_products"], "investments")) {
		errorResult()
		return
	}
	s.mu.Lock()
	current := st.generation == a.generation
	s.mu.Unlock()
	// Plaid bills per Item per month, so the Item is removed as soon as it is verified.
	if !current || !remove() {
		errorResult()
		return
	}
	s.mu.Lock()
	if st.generation != a.generation {
		s.mu.Unlock()
		errorResult()
		return
	}
	st.items[broker] = plaidItem{itemID}
	st.statuses[broker] = brokerState{stateAfter(st.statuses[broker].Status, eventVerified), 1}
	st.checked = iso(s.now())
	snapshot := s.snapshot("plaid", st)
	s.mu.Unlock()
	core.JSON(w, 200, snapshot)
}

// revokePlaid drops only the local status: every Item was removed upstream at
// connect, and any orphan is prune's to retry, so a disconnect never waits on Plaid.
func (s *Service) revokePlaid(_ context.Context, st *aggregateState, rev revocation) error {
	for k := range rev.items {
		s.mu.Lock()
		if st.generation == rev.generation {
			delete(st.items, k)
			st.statuses[k] = brokerState{stateAfter(st.statuses[k].Status, eventDisconnect), 0}
			st.checked = iso(s.now())
		}
		s.mu.Unlock()
	}
	return nil
}
