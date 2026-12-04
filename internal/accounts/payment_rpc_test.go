package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPaidStripeEventUsesOneAtomicRPCWithoutLedgerPreRead(t *testing.T) {
	env := sbEnv()
	env["STRIPE_SECRET_KEY"], env["STRIPE_WEBHOOK_SECRET"] = "dummy", "dummy-webhook"
	calls := 0
	s, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/rest/v1/rpc/apply_stripe_payment" {
			t.Fatal(r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["event"] != "evt_dummy" || body["session"] != "cs_dummy" || body["uid"] != "alice" || body["pips"] != float64(300) {
			t.Fatal(body)
		}
		return response(200, map[string]any{"idempotent": false}), nil
	})
	now := time.Unix(2_000_000_000, 0)
	s.now = func() time.Time { return now }
	raw := `{"id":"evt_dummy","type":"checkout.session.completed","data":{"object":{"id":"cs_dummy","mode":"payment","payment_status":"paid","amount_total":3000,"currency":"cny","metadata":{"user_id":"alice","pack_id":"pack_300"}}}}`
	mac := hmac.New(sha256.New, []byte("dummy-webhook"))
	fmt.Fprintf(mac, "%d.%s", now.Unix(), raw)
	r := httptest.NewRequest("POST", "/api/stripe/webhook", strings.NewReader(raw))
	r.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil))))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || calls != 1 {
		t.Fatal(w.Code, calls, w.Body.String())
	}
}
