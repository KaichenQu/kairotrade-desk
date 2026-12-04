package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestAfdianOfficialSignatureAndMapping(t *testing.T) {
	if got := afdianSign("123", `{"a":333}`, "1624339905", "abc"); got != "a4acc28b81598b7e5d84ebdc3e91710c" {
		t.Fatal(got)
	}
	for _, raw := range []string{"one=kits_10,one=pro_month", "one=unknown", "missing-equals"} {
		if len(afdianPlanMap(raw)) != 0 {
			t.Fatal(raw)
		}
	}
	if afdianPlanMap(" one = kits_10 , two=max_month ")["two"] != "max_month" {
		t.Fatal("mapping")
	}
	emails := afdianEmails("Paid for Person+kt@Example.COM, person+kt@example.com and next@example.com")
	if strings.Join(emails, ",") != "person+kt@example.com,next@example.com" {
		t.Fatal(emails)
	}
}
func TestAfdianConfirmationBoundaryAndAcknowledgement(t *testing.T) {
	for _, scenario := range []string{"confirmed", "api error", "bad sign", "clock skew", "http failure", "invalid response", "retry success", "code mode", "months", "sku count", "multiple skus", "invalid quantity", "missing order", "wrong order", "not paid", "unconfigured", "unknown plan", "duplicate", "no email", "storage failure"} {
		t.Run(scenario, func(t *testing.T) {
			env := sbEnv()
			env["AFDIAN_USER_ID"] = "creator"
			env["AFDIAN_TOKEN"] = "fixture-token"
			env["AFDIAN_PLAN_MAP"] = "paid=max_month"
			env["FREE_DEEPSEEK_PIPS_PER_DAY"] = "50"
			if scenario == "code mode" {
				env["AFDIAN_PLAN_MAP"] = ""
			}
			if scenario == "unconfigured" {
				delete(env, "AFDIAN_TOKEN")
			}
			records, queries := 0, 0
			service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "afdian.com" {
					queries++
					var b map[string]any
					_ = json.NewDecoder(r.Body).Decode(&b)
					if r.URL.Path != "/api/open/query-order" || b["user_id"] != "creator" || b["params"] != `{"out_trade_no":"order-1"}` || b["ts"] != float64(1624339905) || b["sign"] != afdianSign("fixture-token", b["params"].(string), "1624339905", "creator") || b["token"] != nil {
						t.Fatal(r.URL, b)
					}
					if scenario == "bad sign" || scenario == "clock skew" {
						ec := 400005
						if scenario == "clock skew" {
							ec = 400002
						}
						return response(200, map[string]any{"ec": ec, "em": "sensitive fixture-token", "data": map[string]any{"debug": "attacker@example.com"}}), nil
					}
					if scenario == "http failure" {
						return response(503, nil), nil
					}
					if scenario == "invalid response" {
						return response(200, map[string]any{"ec": 200}), nil
					}
					if scenario == "api error" || (scenario == "retry success" && queries == 1) {
						return nil, errors.New("fixture query unavailable")
					}
					id, status, plan, remark := "order-1", 2, "paid", "use real+kt@example.com"
					if scenario == "wrong order" {
						id = "other"
					}
					if scenario == "not paid" {
						status = 1
					}
					if scenario == "unknown plan" {
						plan = "unmapped"
					}
					if scenario == "no email" {
						remark = "thank you"
					}
					month, count := 1, 1
					if scenario == "months" {
						month = 2
					}
					if scenario == "sku count" {
						count = 2
					}
					skus := []any{map[string]any{"count": count}}
					if scenario == "multiple skus" {
						skus = append(skus, map[string]any{"count": 1})
					}
					list := []any{map[string]any{"out_trade_no": id, "status": status, "plan_id": plan, "total_amount": "200.00", "remark": remark, "month": month, "sku_detail": skus}}
					if scenario == "invalid quantity" {
						list[0].(map[string]any)["month"] = "invalid"
					}
					if scenario == "missing order" {
						list = []any{}
					}
					return response(200, map[string]any{"ec": 200, "data": map[string]any{"list": list}}), nil
				}
				if r.URL.Path != "/rest/v1/rpc/record_afdian_order" {
					t.Fatal("split or unrelated grant", r.URL)
				}
				records++
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				confirmed := scenario != "api error" && scenario != "bad sign" && scenario != "clock skew" && scenario != "http failure" && scenario != "invalid response" && scenario != "missing order" && scenario != "wrong order" && scenario != "not paid" && scenario != "unconfigured" && !(scenario == "retry success" && queries == 1)
				if b["confirmed"] != confirmed || b["daily_limit"] != float64(50) || b["order_id"] != "order-1" || len(core.String(b["code_hash_hex"])) != 64 {
					t.Fatal(b)
				}
				if confirmed {
					expectedKind := "max_month"
					if scenario == "unknown plan" || scenario == "code mode" {
						expectedKind = ""
					}
					if b["redemption_kind"] != expectedKind || b["amount"] != "200.00" || b["order_remark"] == "attacker@example.com" {
						t.Fatal(b)
					}
					emails := core.Array(b["emails"])
					if scenario != "no email" && (len(emails) != 1 || emails[0] != "real+kt@example.com") {
						t.Fatal(b)
					}
					wantReview := scenario == "months" || scenario == "sku count" || scenario == "multiple skus" || scenario == "invalid quantity"
					if b["quantity_review"] != wantReview {
						t.Fatal(b)
					}
				} else if b["redemption_kind"] != "" || len(core.Array(b["emails"])) != 0 || b["order_plan"] != "" || b["amount"] != "" || b["order_remark"] != "" || b["quantity_review"] != false {
					t.Fatal("unconfirmed grant metadata", b)
				}
				if scenario == "storage failure" {
					return response(503, nil), nil
				}
				return response(200, map[string]any{"idempotent": records > 1}), nil
			})
			var logs bytes.Buffer
			service.app.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			service.now = func() time.Time { return time.Unix(1624339905, 0) }
			handler := core.Handler(service.app, mux)
			deliveries := 1
			if scenario == "duplicate" || scenario == "retry success" {
				deliveries = 2
			}
			for i := 0; i < deliveries; i++ {
				req := httptest.NewRequest("POST", "/api/afdian/webhook", strings.NewReader(`{"data":{"type":"order","order":{"out_trade_no":"order-1","plan_id":"forged","total_amount":"0.01","remark":"attacker@example.com"}}}`))
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if scenario == "storage failure" || scenario == "api error" || scenario == "bad sign" || scenario == "clock skew" || scenario == "http failure" || scenario == "invalid response" || scenario == "unconfigured" || (scenario == "retry success" && i == 0) {
					if w.Code != 503 {
						t.Fatal(w.Code)
					}
					continue
				}
				m := decoded(t, w)
				if w.Code != 200 || m["ec"] != float64(200) || m["em"] != "" {
					t.Fatal(w.Code, m)
				}
			}
			expectedQueries := deliveries
			if scenario == "unconfigured" {
				expectedQueries = 0
			}
			expectedRecords := deliveries
			if scenario == "missing order" || scenario == "wrong order" || scenario == "not paid" {
				expectedRecords = 0 // definitive non-confirmation is acked without a record
			}
			if records != expectedRecords || queries != expectedQueries {
				t.Fatal(records, queries)
			}
			if strings.Contains(logs.String(), "fixture-token") || strings.Contains(logs.String(), "attacker@example.com") || strings.Contains(logs.String(), "debug") {
				t.Fatal("sensitive confirmation log", logs.String())
			}
			if scenario == "bad sign" || scenario == "clock skew" {
				ec := "400005"
				if scenario == "clock skew" {
					ec = "400002"
				}
				if !strings.Contains(logs.String(), `"ec":`+ec) || !strings.Contains(logs.String(), `"reason":"api_error"`) || !strings.Contains(logs.String(), "AFDIAN_CONFIRM_FAILED") {
					t.Fatal(logs.String())
				}
			}
		})
	}
}
func TestAfdianMalformedAndBodyCaps(t *testing.T) {
	service, mux := fixture(sbEnv(), func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid payload reached network")
		return nil, nil
	})
	for _, raw := range []string{`{`, `{}`, `{"data":{"type":"other","order":{"out_trade_no":"x"}}}`} {
		req := httptest.NewRequest("POST", "/api/afdian/webhook", strings.NewReader(raw))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 200 || decoded(t, w)["ec"] != float64(200) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, known := range []bool{false, true} {
		req := httptest.NewRequest("POST", "/api/afdian/webhook", strings.NewReader(`{"data":"`+strings.Repeat("x", 1<<20)+`"}`))
		if !known {
			req.ContentLength = -1
		}
		w := httptest.NewRecorder()
		core.Handler(service.app, mux).ServeHTTP(w, req)
		if w.Code != 413 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestAfdianModeStartupLog(t *testing.T) {
	for _, mapping := range []string{"", "paid=max_month"} {
		var output bytes.Buffer
		New(&core.App{Env: map[string]string{"AFDIAN_PLAN_MAP": mapping}, Logger: slog.New(slog.NewJSONHandler(&output, nil))})
		mode := "code_auto_reply"
		if mapping != "" {
			mode = "direct_email"
		}
		var log map[string]any
		if json.Unmarshal(output.Bytes(), &log) != nil || log["msg"] != "afdian_delivery_mode" || log["mode"] != mode {
			t.Fatal(output.String())
		}
	}
}

func TestAfdianIPLimitAndReset(t *testing.T) {
	records := 0
	s, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rest/v1/rpc/record_afdian_order" {
			t.Fatal(r.URL)
		}
		records++
		return response(200, nil), nil
	})
	now := time.Unix(1624339905, 0)
	s.now = func() time.Time { return now }
	post := func(peer, forwarded string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/afdian/webhook", strings.NewReader(`{"data":{"type":"order","order":{"out_trade_no":"id"}}}`))
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 30; i++ {
		if w := post("192.0.2.1:1234", "198.51.100.1"); w.Code != 503 {
			t.Fatal(w.Code)
		}
	}
	if w := post("192.0.2.1:5678", "198.51.100.2"); w.Code != 429 || w.Header().Get("Retry-After") == "" || records != 30 {
		t.Fatal(w.Code, records)
	}
	if w := post("192.0.2.2:5678", ""); w.Code != 503 || records != 31 {
		t.Fatal(w.Code, records)
	}
	// Local reverse-proxy requests use only the last valid forwarded address.
	if w := post("127.0.0.1:1234", "spoofed, 192.0.2.1"); w.Code != 429 {
		t.Fatal(w.Code)
	}
	now = now.Add(time.Minute)
	if w := post("192.0.2.1:5678", ""); w.Code != 503 || records != 32 {
		t.Fatal(w.Code, records)
	}
}

func TestAfdianGlobalLimitIgnoresRotatingClientIPs(t *testing.T) {
	upstream := 0
	s, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) { upstream++; return response(200, nil), nil })
	now := time.Unix(1624339905, 0)
	s.now = func() time.Time { return now }
	post := func(i int) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/afdian/webhook", strings.NewReader(`{"data":{"type":"order","order":{"out_trade_no":"id"}}}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("CF-Connecting-IP", fmt.Sprintf("203.0.113.%d", i))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for i := 1; i <= 120; i++ {
		if w := post(i); w.Code == 429 {
			t.Fatal("rejected below the global cap", i)
		}
	}
	before := upstream
	if w := post(121); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal(w.Code)
	}
	if upstream != before { // a rate-limited post must cost no query-order or RPC call
		t.Fatal("rate-limited post reached upstream", upstream-before)
	}
}

func TestAfdianPeerIPPrefersCloudflareClient(t *testing.T) {
	for _, c := range []struct{ peer, cf, xff, want string }{
		{"127.0.0.1:1", "203.0.113.9", "198.51.100.1", "203.0.113.9"},
		{"127.0.0.1:1", "not-an-ip", "spoofed, 198.51.100.1", "198.51.100.1"},
		{"127.0.0.1:1", "", "", "127.0.0.1"},
		{"192.0.2.7:1", "203.0.113.9", "198.51.100.1", "192.0.2.7"},
	} {
		r := httptest.NewRequest("POST", "/api/afdian/webhook", nil)
		r.RemoteAddr = c.peer
		r.Header.Set("CF-Connecting-IP", c.cf)
		r.Header.Set("X-Forwarded-For", c.xff)
		if got := core.ClientIP(r); got != c.want {
			t.Fatal(c, got)
		}
	}
}
