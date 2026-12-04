package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type pack struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Amount   int    `json:"amount"`
	Currency string `json:"currency"`
	Pips     int    `json:"pips"`
}

var packs = []pack{{"wallet_cny_1000", "1000 Kits", 1000, "cny", 100}, {"wallet_cny_10000", "10000 Kits", 10000, "cny", 1000}}

// Preserve issued legacy checkout sessions and their original credit amounts.
var legacyPacks = []pack{{"pack_300", "300 Pips", 3000, "cny", 300}, {"pack_1100", "1100 Pips", 10000, "cny", 1100}, {"pack_3500", "3500 Pips", 30000, "cny", 3500}}

func findPack(id string) *pack {
	for _, p := range legacyPacks {
		if p.ID == id {
			return &p
		}
	}
	if suffix, ok := strings.CutPrefix(id, "wallet_cny_"); ok {
		amount, err := strconv.Atoi(suffix)
		if err == nil && amount >= 500 && amount <= 99_999_900 && amount%100 == 0 && strconv.Itoa(amount) == suffix {
			return &pack{id, strconv.Itoa(amount) + " Kits", amount, "cny", amount / 10}
		}
	}
	return nil
}
func (s *Service) paymentMethods() []string {
	methods := []string{}
	seen := map[string]bool{}
	for _, item := range strings.Split(s.app.Get("STRIPE_PAYMENT_METHODS", "card,wechat_pay,alipay"), ",") {
		method := strings.TrimSpace(item)
		if method != "card" && method != "wechat_pay" && method != "alipay" {
			return nil
		}
		if !seen[method] {
			methods = append(methods, method)
			seen[method] = true
		}
	}
	return methods
}

func (s *Service) paymentsConfigured() bool {
	return s.app.Get("PAYMENTS_ENABLED", "false") == "true" &&
		s.app.Get("STRIPE_SECRET_KEY", "") != "" && s.app.Get("STRIPE_WEBHOOK_SECRET", "") != "" &&
		s.enabled() && len(s.paymentMethods()) > 0
}

func (s *Service) packs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	core.JSON(w, 200, map[string]any{"packs": packs, "afdianUrl": s.app.Get("AFDIAN_URL", ""),
		"basic": map[string]any{"id": "free", "label": "Basic", "priceCny": 0, "dailyFlash": dailyFreeQuestions}, "model": core.ModelKairoLow,
		"plans": []any{map[string]any{"id": "pro", "label": "Pro", "priceCny": 50, "period": "month", "dailyFlash": planProDaily},
			map[string]any{"id": "max", "label": "Max", "priceCny": 200, "period": "month", "dailyFlash": planMaxDaily, "dailyStrong": planStrongDaily}},
		"payments": map[string]any{"configured": s.paymentsConfigured(), "methods": s.paymentMethods(), "adaptivePricing": false},
		"pricing": map[string]any{"currency": "CNY", "markup": 1.5, "unit": "million_tokens",
			"peak":    map[string]any{"cacheHit": .04, "cacheMiss": 2, "output": 8},
			"offPeak": map[string]any{"cacheHit": .02, "cacheMiss": 1, "output": 4}}})
}
func (s *Service) checkout(w http.ResponseWriter, r *http.Request) {
	key := s.app.Get("STRIPE_SECRET_KEY", "")
	if !s.paymentsConfigured() {
		core.Logger(s.app).Warn("checkout_unavailable", "cause", "payments_unconfigured")
		fail(w, 503, core.RequestLanguage(r).Text("支付服务尚未开通。", "Payments are currently unavailable."))
		return
	}
	uid := core.UserFrom(r.Context()).ID
	if uid == "" {
		fail(w, 401, core.RequestLanguage(r).Text("请先登录。", "Not authenticated"))
		return
	}
	body, e := core.ReadJSON(r)
	r = core.WithRequestLanguage(r, core.String(body["lang"]))
	if e != nil {
		fail(w, 400, core.RequestLanguage(r).Text("请求格式无效。", "Invalid request."))
		return
	}
	var p *pack
	if id := core.String(body["pack"]); strings.HasPrefix(id, "wallet_cny_") { // legacy bonus packs stay webhook-only
		p = findPack(id)
	}
	if p == nil {
		fail(w, 400, core.RequestLanguage(r).Text("请输入 ¥5–¥999,999 之间的整数充值金额。", "Enter a whole CNY amount from ¥5 to ¥999,999."))
		return
	}
	method := core.String(body["paymentMethod"])
	if method == "" {
		method = "card"
	}
	allowed := false
	for _, candidate := range s.paymentMethods() {
		allowed = allowed || method == candidate
	}
	if !allowed {
		fail(w, 400, core.RequestLanguage(r).Text("请选择可用的支付方式。", "Choose an available payment method."))
		return
	}
	origin := strings.TrimRight(s.app.Get("PUBLIC_APP_URL", ""), "/")
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
		core.Logger(s.app).Warn("checkout_unavailable", "cause", "public_app_url_invalid")
		fail(w, 503, core.RequestLanguage(r).Text("支付服务尚未开通。", "Payments are currently unavailable."))
		return
	}
	form := url.Values{"mode": {"payment"}, "currency": {p.Currency},
		"payment_method_types[0]": {method}, "adaptive_pricing[enabled]": {"false"},
		"line_items[0][price_data][currency]": {p.Currency}, "line_items[0][price_data][unit_amount]": {strconv.Itoa(p.Amount)},
		"line_items[0][price_data][product_data][name]": {"KairoTrade research balance"}, "line_items[0][quantity]": {"1"},
		"metadata[user_id]": {uid}, "metadata[pack_id]": {p.ID},
		"success_url": {origin + "/?credits=success"}, "cancel_url": {origin + "/?credits=cancel"}}
	if method == "wechat_pay" {
		form.Set("payment_method_options[wechat_pay][client]", "web")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.stripe.com/v1/checkout/sessions", strings.NewReader(form.Encode()))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, e := client.Do(req)
	if e != nil {
		fail(w, 500, core.RequestLanguage(r).Text("支付暂不可用，请稍后重试。", "Payment provider unavailable"))
		return
	}
	defer res.Body.Close()
	var out map[string]any
	e = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&out)
	if e != nil || res.StatusCode >= 300 {
		fail(w, 500, core.RequestLanguage(r).Text("支付暂不可用，请稍后重试。", "Payment provider unavailable"))
		return
	}
	checkoutURL, err := url.Parse(core.String(out["url"]))
	if err != nil || checkoutURL.Scheme != "https" || checkoutURL.Host != "checkout.stripe.com" || checkoutURL.User != nil || checkoutURL.Fragment != "" {
		fail(w, 502, core.RequestLanguage(r).Text("收银台地址暂不可用。", "Checkout is temporarily unavailable."))
		return
	}
	core.JSON(w, 200, map[string]any{"url": checkoutURL.String()})
}
func validStripe(body []byte, header, secret string, now time.Time) bool {
	var ts string
	var sigs []string
	for _, p := range strings.Split(header, ",") {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			continue
		}
		if kv[0] == "t" {
			ts = kv[1]
		}
		if kv[0] == "v1" {
			sigs = append(sigs, kv[1])
		}
	}
	stamp, e := strconv.ParseInt(ts, 10, 64)
	if e != nil || now.Unix()-stamp > 300 || stamp-now.Unix() > 300 {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(body)
	for _, s := range sigs {
		b, e := hex.DecodeString(s)
		if e == nil && hmac.Equal(b, m.Sum(nil)) {
			return true
		}
	}
	return false
}
func (s *Service) webhook(w http.ResponseWriter, r *http.Request) {
	secret := s.app.Get("STRIPE_WEBHOOK_SECRET", "")
	if secret == "" || s.app.Get("STRIPE_SECRET_KEY", "") == "" {
		fail(w, 503, core.RequestLanguage(r).Text("支付通知尚未配置。", "Webhook not configured"))
		return
	}
	raw, e := io.ReadAll(r.Body)
	if e != nil || !validStripe(raw, r.Header.Get("Stripe-Signature"), secret, s.now()) {
		fail(w, 400, core.RequestLanguage(r).Text("支付通知签名无效。", "Webhook signature invalid"))
		return
	}
	var event map[string]any
	if json.Unmarshal(raw, &event) != nil {
		fail(w, 400, core.RequestLanguage(r).Text("支付通知签名无效。", "Webhook signature invalid"))
		return
	}
	if kind := core.String(event["type"]); kind == "checkout.session.completed" || kind == "checkout.session.async_payment_succeeded" {
		session := core.Object(core.Object(event["data"])["object"])
		meta := core.Object(session["metadata"])
		uid := core.String(meta["user_id"])
		p := findPack(core.String(meta["pack_id"]))
		if uid == "" || p == nil || !s.enabled() {
			fail(w, 503, core.RequestLanguage(r).Text("充值暂不可用。", "Payment crediting is unavailable"))
			return
		}
		if kind == "checkout.session.completed" && session["payment_status"] == "unpaid" {
			core.JSON(w, 200, map[string]any{"received": true, "pending": true})
			return
		}
		if session["payment_status"] != "paid" || session["mode"] != "payment" ||
			session["currency"] != p.Currency || core.Number(session["amount_total"]) != float64(p.Amount) ||
			core.String(session["id"]) == "" || core.String(event["id"]) == "" {
			fail(w, 400, core.RequestLanguage(r).Text("付款信息与所购额度不符。", "Payment details do not match the purchased pack"))
			return
		}
		rpc := "apply_stripe_payment"
		args := map[string]any{"uid": uid, "event": event["id"], "session": session["id"], "pack": p.ID,
			"amount": p.Amount, "currency": p.Currency, "pips": p.Pips}
		if rawPresentment := session["presentment_details"]; rawPresentment != nil {
			presentment := core.Object(rawPresentment)
			amount, ok := presentment["presentment_amount"].(float64)
			currency := core.String(presentment["presentment_currency"])
			if !ok || amount < 1 || amount > 9_007_199_254_740_991 || amount != float64(int64(amount)) || len(currency) != 3 || strings.Trim(currency, "abcdefghijklmnopqrstuvwxyz") != "" {
				fail(w, 400, core.RequestLanguage(r).Text("付款币种信息无效。", "Payment currency details are invalid"))
				return
			}
			rpc = "apply_stripe_payment_with_presentment"
			args["presentment_amount"], args["presentment_currency"] = int64(amount), currency
		}
		value, err := s.rpc(r.Context(), rpc, args)
		if err != nil {
			fail(w, 500, core.RequestLanguage(r).Text("充值失败。", "Payment crediting failed"))
			return
		}
		idempotent, ok := core.Object(value)["idempotent"].(bool)
		if !ok {
			fail(w, 500, core.RequestLanguage(r).Text("充值失败。", "Payment crediting failed"))
			return
		}
		core.JSON(w, 200, map[string]any{"received": true, "idempotent": idempotent})
		return
	}
	core.JSON(w, 200, map[string]any{"received": true})
}
