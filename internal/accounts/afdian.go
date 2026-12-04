package accounts

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kairotrade/internal/core"
)

var afdianEmail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

func afdianSign(token, params, ts, user string) string {
	sum := md5.Sum([]byte(token + "params" + params + "ts" + ts + "user_id" + user))
	return hex.EncodeToString(sum[:])
}
func afdianPlanMap(raw string) map[string]string {
	result := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		id, kind, ok := strings.Cut(strings.TrimSpace(pair), "=")
		id, kind = strings.TrimSpace(id), strings.TrimSpace(kind)
		if !ok || id == "" || !validCodeKind(kind) || result[id] != "" {
			return nil
		}
		result[id] = kind
	}
	return result
}
func afdianEmails(remark string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, email := range afdianEmail.FindAllString(remark, -1) {
		email = strings.ToLower(email)
		if !seen[email] {
			seen[email] = true
			result = append(result, email)
		}
	}
	return result
}

type afdianConfirmation struct {
	order  map[string]any
	ec     int
	reason string
	retry  bool
}

func (s *Service) confirmAfdian(ctx context.Context, id string) afdianConfirmation {
	user, token := s.app.Get("AFDIAN_USER_ID", ""), s.app.Get("AFDIAN_TOKEN", "")
	if user == "" || token == "" {
		return afdianConfirmation{reason: "configuration_missing", retry: true}
	}
	params, _ := json.Marshal(map[string]any{"out_trade_no": id})
	now := s.now().Unix()
	ts := strconv.FormatInt(now, 10)
	body := map[string]any{"user_id": user, "params": string(params), "ts": now, "sign": afdianSign(token, string(params), ts, user)}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var response map[string]any
	status, err := core.FetchJSON(ctx, &client, "POST", "https://afdian.com/api/open/query-order", map[string]string{"Content-Type": "application/json"}, body, &response)
	if err != nil {
		reason := "invalid_response"
		if status == 0 {
			reason = "network_error"
		} else if status < 200 || status >= 300 {
			reason = "http_error"
		}
		return afdianConfirmation{reason: reason, retry: true}
	}
	ec, e := creditNumber(response["ec"])
	if e != nil {
		return afdianConfirmation{reason: "invalid_response", retry: true}
	}
	if ec != 200 {
		return afdianConfirmation{ec: int(ec), reason: "api_error", retry: true}
	}
	list, ok := core.Object(response["data"])["list"].([]any)
	if !ok {
		return afdianConfirmation{ec: 200, reason: "invalid_response", retry: true}
	}
	for _, item := range list {
		order := core.Object(item)
		if order["out_trade_no"] != id {
			continue
		}
		status, err := creditNumber(order["status"])
		if err != nil {
			return afdianConfirmation{ec: 200, reason: "invalid_response", retry: true}
		}
		if status == 2 {
			return afdianConfirmation{order: order, ec: 200}
		}
		return afdianConfirmation{ec: 200, reason: "order_not_paid"}
	}
	return afdianConfirmation{ec: 200, reason: "order_not_found"}
}

func afdianQuantityReview(order map[string]any) bool {
	if raw, present := order["month"]; present {
		month, err := creditNumber(raw)
		if err != nil || month != 1 {
			return true
		}
	}
	if order["sku_detail"] == nil {
		return false
	}
	items, ok := order["sku_detail"].([]any)
	if !ok {
		return true
	}
	units := 0
	for _, item := range items {
		count, err := creditNumber(core.Object(item)["count"])
		if err != nil || count != 1 {
			return true
		}
		units++
	}
	return units > 1
}

// The "*" bucket caps total webhook volume: a direct-to-origin client can forge CF-Connecting-IP
// to rotate per-IP buckets, and each forged notification still costs one query-order API call.
// Per-IP is checked first so posts it rejects do not consume the global budget.
func (s *Service) allowAfdian(ip string) bool {
	return s.allowWindow(&s.afdianAttempts, ip, 30) && s.allowWindow(&s.afdianAttempts, "*", 120)
}
func (s *Service) afdianWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.allowAfdian(core.ClientIP(r)) {
		w.Header().Set("Retry-After", "60")
		core.JSON(w, 429, map[string]any{"ec": 429, "em": "too many notifications"})
		return
	}
	ack := func() { core.JSON(w, 200, map[string]any{"ec": 200, "em": ""}) }
	body, err := core.ReadJSON(r)
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		coded(w, 413, core.RequestLanguage(r).Text("请求内容过大。", "The request is too large."), "BODY_TOO_LARGE")
		return
	}
	data := core.Object(body["data"])
	order := core.Object(data["order"])
	id := core.String(order["out_trade_no"])
	if err != nil || data["type"] != "order" || id == "" || len(id) > 128 {
		core.LogFailure(s.app, r, "AFDIAN_INVALID_PAYLOAD", nil)
		ack()
		return
	}
	confirmation := s.confirmAfdian(r.Context(), id)
	confirmed := confirmation.order != nil
	plan, remark, amount := "", "", ""
	emails := []string{}
	kind := ""
	quantityReview := false
	if confirmed {
		order = confirmation.order
		plan, remark, amount = core.String(order["plan_id"]), core.String(order["remark"]), core.String(order["total_amount"])
		if len(plan) > 128 {
			plan = ""
		}
		if len(remark) > 10000 {
			remark = remark[:10000]
		}
		emails = afdianEmails(remark)
		kind = afdianPlanMap(s.app.Get("AFDIAN_PLAN_MAP", ""))[plan]
		quantityReview = afdianQuantityReview(order)
	} else {
		core.Logger(s.app).Warn("afdian_confirmation_failed", "request_id", core.RequestID(r.Context()),
			"code", "AFDIAN_CONFIRM_FAILED", "ec", confirmation.ec, "reason", confirmation.reason)
	}
	if !confirmed && !confirmation.retry { // definitive not-found/unpaid: nothing to record, no row for forged ids
		ack()
		return
	}
	code, err := newRedemptionCode()
	if err != nil {
		core.JSON(w, 503, map[string]any{"ec": 500, "em": "storage unavailable"})
		return
	}
	canonical, _ := normalizeCode(code)
	_, daily, _, policyErr := s.creditPolicy()
	if policyErr != nil {
		daily = 200
	}
	_, err = s.rpc(r.Context(), "record_afdian_order", map[string]any{"order_id": id, "order_plan": plan, "amount": amount,
		"order_remark": remark, "confirmed": confirmed, "redemption_kind": kind, "emails": emails, "code_hash_hex": hashCode(canonical), "daily_limit": daily, "quantity_review": quantityReview})
	if err != nil {
		core.LogFailure(s.app, r, "AFDIAN_RECORD_FAILED", err)
		core.JSON(w, 503, map[string]any{"ec": 500, "em": "storage unavailable"})
		return
	}
	if confirmation.retry {
		core.JSON(w, 503, map[string]any{"ec": 500, "em": "confirmation unavailable"})
		return
	}
	ack()
}
