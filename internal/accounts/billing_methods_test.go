package accounts

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCheckoutPaymentMethodsUseServerAmountsAndTrustedReturnURL(t *testing.T) {
	for _, method := range []string{"card", "wechat_pay", "alipay"} {
		t.Run(method, func(t *testing.T) {
			env := sbEnv()
			env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "fixture-key", "fixture-webhook"
			env["PAYMENTS_ENABLED"] = "true"
			env["PUBLIC_APP_URL"] = "https://app.example.com"
			calls := 0
			_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://api.stripe.com/v1/checkout/sessions" {
					t.Fatal(r.URL)
				}
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				if r.PostForm.Get("payment_method_types[0]") != method || r.PostForm.Get("line_items[0][price_data][unit_amount]") != "3000" || r.PostForm.Get("line_items[0][price_data][currency]") != "cny" || r.PostForm.Get("metadata[user_id]") != "alice" || r.PostForm.Get("adaptive_pricing[enabled]") != "false" {
					t.Fatal(r.PostForm)
				}
				if r.PostForm.Get("success_url") != "https://app.example.com/?credits=success" {
					t.Fatal("untrusted checkout return URL")
				}
				if (r.PostForm.Get("payment_method_options[wechat_pay][client]") == "web") != (method == "wechat_pay") {
					t.Fatal("wallet options mixed")
				}
				return response(200, map[string]any{"url": "https://checkout.stripe.com/c/pay/fixture"}), nil
			})
			body := map[string]any{"pack": "wallet_cny_3000", "paymentMethod": method, "amount": 1, "currency": "usd"}
			w := invoke(mux, "POST", "/api/checkout", body, "", "alice", "https://untrusted.example")
			if w.Code != 200 || calls != 1 {
				t.Fatal(w.Code, calls, w.Body.String())
			}
		})
	}
}

func TestPaymentAvailabilityAndMethodValidation(t *testing.T) {
	env := sbEnv()
	_, mux := fixture(env, func(*http.Request) (*http.Response, error) {
		t.Fatal("unconfigured payment contacted provider")
		return nil, nil
	})
	w := invoke(mux, "GET", "/api/packs", nil, "", "alice", "")
	if core.Object(decoded(t, w)["payments"])["configured"] != false {
		t.Fatal(w.Body.String())
	}
	if w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": "wallet_cny_3000"}, "", "alice", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
	env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "fixture-key", "fixture-webhook"
	_, mux = fixture(env, func(*http.Request) (*http.Response, error) {
		t.Fatal("disabled payment contacted provider")
		return nil, nil
	})
	if w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": "wallet_cny_3000"}, "", "alice", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
	env["PAYMENTS_ENABLED"] = "true"
	env["STRIPE_PAYMENT_METHODS"] = "card"
	_, mux = fixture(env, func(*http.Request) (*http.Response, error) {
		t.Fatal("unapproved method contacted provider")
		return nil, nil
	})
	for _, method := range []string{"wechat_pay", "alipay", "unknown"} {
		if w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": "wallet_cny_3000", "paymentMethod": method}, "", "alice", ""); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
}

func TestCheckoutRejectsForeignCheckoutURLAndRedirect(t *testing.T) {
	for _, address := range []string{"https://untrusted.example/pay", "http://checkout.stripe.com/pay", "https://checkout.stripe.com@untrusted.example/pay"} {
		env := sbEnv()
		env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "fixture-key", "fixture-webhook"
		env["PAYMENTS_ENABLED"] = "true"
		env["PUBLIC_APP_URL"] = "https://app.example.com"
		_, mux := fixture(env, func(*http.Request) (*http.Response, error) { return response(200, map[string]any{"url": address}), nil })
		if w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": "wallet_cny_3000"}, "", "alice", ""); w.Code != 502 {
			t.Fatal(w.Code)
		}
	}
}

func TestWholeYuanTopupsValidateAmountsBeforeContactingStripe(t *testing.T) {
	env := sbEnv()
	env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"], env["PAYMENTS_ENABLED"] = "fixture-key", "fixture-webhook", "true"
	env["PUBLIC_APP_URL"] = "https://app.example.com"
	calls := 0
	_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		calls++
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		amount := r.PostForm.Get("line_items[0][price_data][unit_amount]")
		if r.PostForm.Get("metadata[pack_id]") != "wallet_cny_"+amount || r.PostForm.Get("line_items[0][price_data][currency]") != "cny" {
			t.Fatal(r.PostForm)
		}
		return response(200, map[string]any{"url": "https://checkout.stripe.com/c/pay/fixture"}), nil
	})
	options := decoded(t, invoke(mux, "GET", "/api/packs", nil, "", "alice", ""))
	choices := options["packs"].([]any)
	if len(choices) != 2 || core.Object(choices[0])["amount"] != float64(1000) || core.Object(choices[1])["amount"] != float64(10000) {
		t.Fatal(choices)
	}
	for _, id := range []string{"wallet_cny_500", "wallet_cny_1000", "wallet_cny_10000", "wallet_cny_12300", "wallet_cny_99999900"} {
		w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": id, "amount": 1, "currency": "usd"}, "", "alice", "")
		if w.Code != 200 {
			t.Fatal(id, w.Code, w.Body.String())
		}
	}
	for _, id := range []string{"wallet_cny_0", "wallet_cny_400", "wallet_cny_501", "wallet_cny_100000000", "wallet_cny_0500", "wallet_cny_+500", "wallet_cny_5e2", "wallet_cny_500.0", "wallet_cny_9999999999999999999999", "unknown", "pack_3500"} {
		w := invoke(mux, "POST", "/api/checkout", map[string]any{"pack": id}, "", "alice", "")
		if w.Code != 400 {
			t.Fatal(id, w.Code, w.Body.String())
		}
	}
	if calls != 5 {
		t.Fatal("invalid top-up contacted Stripe", calls)
	}
}

func TestCustomTopupWebhookRejectsMismatchedAmountBeforeCrediting(t *testing.T) {
	env := sbEnv()
	env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "fixture-key", "fixture-webhook"
	calls := 0
	service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		calls++
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/rest/v1/rpc/apply_stripe_payment" || args["amount"] != float64(500) || args["pips"] != float64(50) || args["currency"] != "cny" || args["pack"] != "wallet_cny_500" {
			t.Fatal(r.URL.Path, args)
		}
		return response(200, map[string]any{"idempotent": false}), nil
	})
	now := time.Unix(2_000_000_000, 0)
	service.now = func() time.Time { return now }
	for _, amount := range []int{499, 501, 500} {
		session := map[string]any{"id": "cs_custom", "mode": "payment", "payment_status": "paid", "amount_total": amount, "currency": "cny", "metadata": map[string]any{"user_id": "alice", "pack_id": "wallet_cny_500"}}
		raw, _ := json.Marshal(map[string]any{"id": "evt_custom", "type": "checkout.session.completed", "data": map[string]any{"object": session}})
		mac := hmac.New(sha256.New, []byte("fixture-webhook"))
		fmt.Fprintf(mac, "%d.%s", now.Unix(), raw)
		r := httptest.NewRequest("POST", "/api/stripe/webhook", bytes.NewReader(raw))
		r.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil))))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if (w.Code == 200) != (amount == 500) {
			t.Fatal(amount, w.Code, w.Body.String())
		}
	}
	if calls != 1 {
		t.Fatal("mismatched amount reached credit ledger", calls)
	}
}

func TestPresentmentReceiptPreservesOriginalCreditAmount(t *testing.T) {
	env := sbEnv()
	env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "fixture-key", "fixture-webhook"
	calls := 0
	service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/rest/v1/rpc/apply_stripe_payment_with_presentment" {
			t.Fatal(r.URL.Path)
		}
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Fatal(err)
		}
		if args["amount"] != float64(3000) || args["currency"] != "cny" || args["pips"] != float64(300) || args["presentment_amount"] != float64(451) || args["presentment_currency"] != "usd" || args["uid"] != "alice" {
			t.Fatal(args)
		}
		return response(200, map[string]any{"idempotent": false}), nil
	})
	now := time.Unix(2_000_000_000, 0)
	service.now = func() time.Time { return now }
	session := map[string]any{"id": "cs_fx_fixture", "mode": "payment", "payment_status": "paid", "amount_total": 3000, "currency": "cny", "metadata": map[string]any{"user_id": "alice", "pack_id": "pack_300"}, "presentment_details": map[string]any{"presentment_amount": 451, "presentment_currency": "usd"}}
	for _, valid := range []bool{true, false} {
		if !valid {
			session["presentment_details"] = map[string]any{"presentment_amount": 1.2, "presentment_currency": "usd"}
		}
		raw, _ := json.Marshal(map[string]any{"id": "evt_fx_fixture", "type": "checkout.session.completed", "data": map[string]any{"object": session}})
		mac := hmac.New(sha256.New, []byte("fixture-webhook"))
		fmt.Fprintf(mac, "%d.%s", now.Unix(), raw)
		r := httptest.NewRequest("POST", "/api/stripe/webhook", bytes.NewReader(raw))
		r.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil))))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		expected := 400
		if valid {
			expected = 200
		}
		if w.Code != expected || calls != 1 {
			t.Fatal(w.Code, calls, w.Body.String())
		}
	}
}
