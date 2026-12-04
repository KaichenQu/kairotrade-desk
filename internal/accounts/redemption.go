package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"kairotrade/internal/core"
)

const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

type redeemAttempt struct {
	since time.Time
	count int
}

func normalizeCode(raw string) (string, error) {
	code := strings.NewReplacer("-", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(strings.TrimSpace(raw)))
	if len(code) != 14 || !strings.HasPrefix(code, "KT") {
		return "", errors.New("invalid code")
	}
	for _, c := range code[2:] {
		if !strings.ContainsRune(codeAlphabet, c) {
			return "", errors.New("invalid code")
		}
	}
	return code, nil
}
func hashCode(canonical string) string {
	h := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(h[:])
}
func validCodeKind(kind string) bool {
	return kind == "kits_10" || kind == "kits_100" || kind == "pro_month" || kind == "max_month"
}

func (s *Service) allowRedeem(uid string) bool { return s.allowWindow(&s.redeemAttempts, uid, 10) }
func (s *Service) allowWindow(attempts *map[string]redeemAttempt, key string, limit int) bool {
	// Per-process fixed window; replicas do not share the budget.
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if *attempts == nil {
		*attempts = map[string]redeemAttempt{}
	}
	for k, a := range *attempts {
		if !now.Before(a.since.Add(time.Minute)) {
			delete(*attempts, k)
		}
	}
	a := (*attempts)[key]
	if a.count == 0 {
		a.since = now
	}
	if a.count >= limit {
		return false
	}
	a.count++
	(*attempts)[key] = a
	return true
}
func (s *Service) redeem(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.user(w, r)
	if !ok {
		return
	}
	body, parseErr := core.ReadJSON(r)
	raw, present := body["lang"]
	bodyLang, isString := raw.(string)
	validLang := !present || isString && core.ValidLanguage(bodyLang)
	lang := core.RequestLanguage(r, bodyLang)
	failure := func(status int, code string) {
		messages := map[string]core.Bilingual{
			"REDEEM_INVALID":        core.Copy("兑换码无效。", "Invalid redemption code."),
			"REDEEM_USED":           core.Copy("兑换码已使用。", "This redemption code has already been used."),
			"REDEEM_RATE_LIMITED":   core.Copy("兑换尝试过于频繁，请稍后重试。", "Too many redemption attempts. Please try again later."),
			"REDEEM_NOT_APPLICABLE": core.Copy("当前已是 Max，无需兑换 Pro", "Max is active. You don’t need a Pro code."),
			"CREDITS_UNAVAILABLE":   core.Copy("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."),
		}
		coded(w, status, messages[code].Text(lang), code)
	}
	if !s.allowRedeem(uid) {
		failure(429, "REDEEM_RATE_LIMITED")
		return
	}
	code, err := normalizeCode(core.String(body["code"]))
	if parseErr != nil || !validLang || err != nil {
		failure(400, "REDEEM_INVALID")
		return
	}
	_, daily, _, err := s.creditPolicy()
	if err != nil {
		failure(503, "CREDITS_UNAVAILABLE")
		return
	}
	value, err := s.rpc(r.Context(), "redeem_code", map[string]any{"uid": uid, "code_hash_hex": hashCode(code), "daily_limit": daily})
	result := core.Object(value)
	if err != nil {
		failure(503, "CREDITS_UNAVAILABLE")
		return
	}
	if result["ok"] == false {
		code := core.String(result["code"])
		switch code {
		case "REDEEM_INVALID":
			failure(400, code)
			return
		case "REDEEM_USED", "REDEEM_NOT_APPLICABLE":
			failure(409, code)
			return
		}
	}
	if result["ok"] != true {
		failure(503, "CREDITS_UNAVAILABLE")
		return
	}
	// The RPC has committed the grant. A response-shape mismatch must never turn it into a failed redemption.
	credits := core.Object(result["credits"])
	if normalized, err := s.creditResponse(credits, daily); err == nil {
		credits = normalized
	} else {
		// The grant committed, but unchecked database fields must not reach the browser.
		raw := credits
		credits = map[string]any{"enabled": false, "model": core.ModelKairoLow}
		if remaining, err := creditNumber(raw["freeDeepseekRemaining"]); err == nil && remaining >= 0 && remaining <= float64(daily) {
			credits["freeModelRemaining"] = remaining
		}
		if plan, err := planFields(raw); err == nil {
			for key, value := range plan {
				credits[key] = value
			}
		}
		core.Logger(s.app).Warn("redemption_credit_state_pending")
	}
	core.JSON(w, 200, map[string]any{"kind": result["kind"], "kitsAdded": result["kitsAdded"], "plan": credits["plan"], "planExpiresAt": credits["planExpiresAt"], "credits": credits})
}
func (s *Service) createCodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	expected := sha256.Sum256([]byte(s.app.Get("ADMIN_TOKEN", "")))
	supplied := sha256.Sum256([]byte(r.Header.Get("X-Admin-Token")))
	if s.app.Get("ADMIN_TOKEN", "") == "" || subtle.ConstantTimeCompare(expected[:], supplied[:]) != 1 || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	b, err := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(b["lang"]))
	count, e := creditNumber(b["count"])
	kind := core.String(b["kind"])
	if err != nil || e != nil || count < 1 || count > 500 || !validCodeKind(kind) {
		fail(w, 400, core.RequestLanguage(r).Text("请选择兑换码类型并输入有效数量。", "Choose a redemption code type and enter a valid quantity."))
		return
	}
	if !s.enabled() {
		coded(w, 503, core.RequestLanguage(r).Text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "CREDITS_UNAVAILABLE")
		return
	}
	codes := make([]string, 0, int(count))
	rows := make([]any, 0, int(count))
	for i := 0; i < int(count); i++ {
		code, err := newRedemptionCode()
		if err != nil {
			fail(w, 503, core.RequestLanguage(r).Text("暂时无法生成兑换码。", "Code generation unavailable"))
			return
		}
		canonical, _ := normalizeCode(code)
		rows = append(rows, map[string]any{"code_hash": "\\x" + hashCode(canonical), "kind": kind, "created_from": "admin"})
		codes = append(codes, code)
	}
	if err := s.insert(r.Context(), "redemption_codes", rows); err != nil {
		coded(w, 503, core.RequestLanguage(r).Text("额度服务暂时不可用。", "Credits are temporarily unavailable. Please try again later."), "CREDITS_UNAVAILABLE")
		return
	}
	core.JSON(w, 200, map[string]any{"codes": codes})
}

func newRedemptionCode() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	for j := range raw {
		raw[j] = codeAlphabet[int(raw[j])%len(codeAlphabet)]
	}
	return "KT-" + string(raw[:4]) + "-" + string(raw[4:8]) + "-" + string(raw[8:]), nil
}
