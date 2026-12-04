package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func planCreditFixture(plan string) map[string]any {
	flash, strong := 0, 0
	var expiry any
	if plan != "free" {
		flash = 30
		expiry = "2026-12-01T00:00:00Z"
	}
	if plan == "max" {
		strong = 20
	}
	return map[string]any{"balanceUnits": 0, "reservedUnits": 0, "unitVersion": 1, "currency": "CNY", "unitsPerYuan": 100000000,
		"freeDeepseekRemaining": 200, "freeQuestionsRemaining": 5, "dailyFreeQuestionsLimit": 5, "welcomeQuestionsRemaining": 100,
		"welcomeQuestionsLimit": 100, "enabled": true, "plan": plan, "planExpiresAt": expiry, "planFlashRemaining": flash,
		"planFlashLimit": flash, "planStrongRemaining": strong, "planStrongLimit": strong}
}
func TestCodeNormalization(t *testing.T) {
	for _, raw := range []string{"KT-0123-4567-89AZ", " kt-0123-4567-89az ", "KT0123456789AZ", "KT-OI23-4567-89AZ", "KT-OL23-4567-89AZ"} {
		code, err := normalizeCode(raw)
		if err != nil || code != "KT0123456789AZ" {
			t.Fatal(code, err)
		}
	}
	for _, raw := range []string{"", "KT-0123-4567-89AU", "XX-0123-4567-89AZ", "KT-0123-4567-89A", "KT-0123-4567-89AＺ"} {
		if _, err := normalizeCode(raw); err == nil {
			t.Fatal(raw)
		}
	}
}
func TestRedeemContractAndRateLimit(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
	}{{"", 200}, {"REDEEM_INVALID", 400}, {"REDEEM_USED", 409}} {
		s, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
			var args map[string]any
			_ = json.NewDecoder(r.Body).Decode(&args)
			if r.URL.Path != "/rest/v1/rpc/redeem_code" || args["uid"] != "alice" || args["code_hash_hex"] != hashCode("KT0123456789AZ") || args["daily_limit"] != float64(200) {
				t.Fatal(r.URL, args)
			}
			if tc.code != "" {
				return response(200, map[string]any{"ok": false, "code": tc.code}), nil
			}
			return response(200, map[string]any{"ok": true, "kind": "pro_month", "kitsAdded": 0, "credits": planCreditFixture("pro")}), nil
		})
		now := time.Date(2026, 10, 21, 23, 59, 59, 0, time.UTC)
		s.now = func() time.Time { return now }
		if w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "KT0123456789AZ"}, "", "", ""); w.Code != 401 {
			t.Fatal(w.Code)
		}
		for i := 0; i < 10; i++ {
			w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "kt-0123-4567-89az"}, "", "alice", "")
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
			if tc.status == 200 && core.Object(decoded(t, w)["credits"])["freeResetAt"] != "2026-10-22T00:00:00Z" {
				t.Fatal(w.Body.String())
			}
		}
		w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "bad"}, "", "alice", "")
		if w.Code != 429 || decoded(t, w)["code"] != "REDEEM_RATE_LIMITED" {
			t.Fatal(w.Body.String())
		}
		if w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "bad"}, "", "bob", ""); w.Code != 400 {
			t.Fatal(w.Code)
		}
		now = now.Add(time.Minute)
		if w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "bad"}, "", "alice", ""); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
}
func TestRedeemConcurrentLimit(t *testing.T) {
	s := New(&core.App{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.allowRedeem("alice") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 10 {
		t.Fatal(allowed)
	}
}
func TestAdminCodesUseHashesAndHideRoute(t *testing.T) {
	for _, token := range []string{"", "test-admin"} {
		env := sbEnv()
		env["ADMIN_TOKEN"] = token
		inserts := 0
		hashes := map[string]bool{}
		s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
			inserts++
			var rows []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&rows)
			if r.URL.Path != "/rest/v1/redemption_codes" || r.Header.Get("apikey") != "test-service-key" || len(rows) != 500 {
				t.Fatal(r.URL, len(rows))
			}
			for _, row := range rows {
				h := core.String(row["code_hash"])
				if len(h) != 66 || row["created_from"] != "admin" || row["kind"] != "max_month" || hashes[h] {
					t.Fatal(row)
				}
				hashes[h] = true
			}
			return response(201, nil), nil
		})
		mux := http.NewServeMux()
		s.Register(mux)
		h := core.Handler(s.app, mux)
		request := func(header string, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", "/api/admin/redemption-codes", strings.NewReader(body))
			r.Header.Set("X-Admin-Token", header)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		for _, bad := range []string{"", "wrong"} {
			if w := request(bad, `{"kind":"max_month","count":500}`); w.Code != 404 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
		if token == "" {
			continue
		}
		for _, body := range []string{`{}`, `{"kind":"bad","count":1}`, `{"kind":"max_month","count":0}`, `{"kind":"max_month","count":501}`, `{"kind":"max_month","count":1.5}`} {
			if w := request(token, body); w.Code != 400 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
		w := request(token, `{"kind":"max_month","count":500}`)
		if w.Code != 200 || inserts != 1 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body.String(), inserts)
		}
		codes := core.Array(decoded(t, w)["codes"])
		if len(codes) != 500 {
			t.Fatal(len(codes))
		}
		for _, v := range codes {
			raw := core.String(v)
			canonical, err := normalizeCode(raw)
			digest := sha256.Sum256([]byte(canonical))
			if err != nil || len(raw) != 17 || !hashes["\\x"+hex.EncodeToString(digest[:])] {
				t.Fatal(raw, err)
			}
		}
	}
}
func TestCreditPlansAndSchema16Compatibility(t *testing.T) {
	for _, plan := range []string{"free", "pro", "max", "legacy", "bad", "overflow", "partial"} {
		_, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
			m := planCreditFixture("free")
			if plan == "legacy" {
				for k := range m {
					if strings.HasPrefix(k, "plan") {
						delete(m, k)
					}
				}
			} else if plan == "overflow" {
				m["planFlashRemaining"] = 31
			} else if plan == "partial" {
				delete(m, "planStrongLimit")
			} else {
				m = planCreditFixture(plan)
			}
			return response(200, m), nil
		})
		w := invoke(mux, "GET", "/api/credits", nil, "", "alice", "")
		expected := 200
		if plan == "bad" || plan == "overflow" || plan == "partial" {
			expected = 503
		}
		if w.Code != expected {
			t.Fatal(plan, w.Code, w.Body.String())
		}
		if plan == "legacy" && decoded(t, w)["plan"] != "free" {
			t.Fatal(w.Body.String())
		}
	}
	env := sbEnv()
	env["AFDIAN_URL"] = "https://afdian.com/a/fixture"
	_, mux := fixture(env, nil)
	w := invoke(mux, "GET", "/api/packs", nil, "", "alice", "")
	m := decoded(t, w)
	if m["afdianUrl"] != env["AFDIAN_URL"] || len(core.Array(m["plans"])) != 2 {
		t.Fatal(m)
	}
}

func TestRedeemHexPolicyAndCommittedState(t *testing.T) {
	for _, malformed := range []bool{false, true} {
		env := sbEnv()
		env["FREE_DEEPSEEK_PIPS_PER_DAY"] = "50"
		calls := 0
		_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
			calls++
			var args map[string]any
			_ = json.NewDecoder(r.Body).Decode(&args)
			if r.URL.Path != "/rest/v1/rpc/redeem_code" || args["code_hash_hex"] != "1bd29c1562bb498ea4a9b440f037a483a58351d0d4d43ca9d66bcd4bce3c289a" || args["daily_limit"] != float64(50) {
				t.Fatal(r.URL, args)
			}
			state := planCreditFixture("pro")
			state["freeDeepseekRemaining"] = 50
			if malformed {
				delete(state, "balanceUnits")
			}
			return response(200, map[string]any{"ok": true, "kind": "pro_month", "kitsAdded": 0, "credits": state}), nil
		})
		w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "kt-oi23-4567-89az"}, "", "alice", "")
		if w.Code != 200 || calls != 1 || core.Object(decoded(t, w)["credits"])["freeModelRemaining"] != float64(50) {
			t.Fatal(w.Code, w.Body.String(), calls)
		}
	}
}
func TestRedeemNotApplicableKeepsNeutralPlanMessage(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		_, mux := fixture(sbEnv(), func(*http.Request) (*http.Response, error) {
			return response(200, map[string]any{"ok": false, "code": "REDEEM_NOT_APPLICABLE"}), nil
		})
		w := invoke(mux, "POST", "/api/redeem", map[string]any{"code": "KT0123456789AZ", "lang": lang}, "", "alice", "")
		message := "当前已是 Max，无需兑换 Pro"
		if lang == "en" {
			message = "Max is active. You don’t need a Pro code."
		}
		m := decoded(t, w)
		if w.Code != 409 || m["code"] != "REDEEM_NOT_APPLICABLE" || m["error"] != message {
			t.Fatal(w.Code, m)
		}
	}
}

func TestAdminUnknownMethodsNeverExposeAllowHeader(t *testing.T) {
	for _, configured := range []bool{false, true} {
		env := sbEnv()
		if configured {
			env["ADMIN_TOKEN"] = "fixture-admin"
		}
		service, mux := fixture(env, func(*http.Request) (*http.Response, error) { t.Fatal("hidden route reached database"); return nil, nil })
		handler := core.Handler(service.app, mux)
		for _, method := range []string{"GET", "HEAD", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE", "POST"} {
			for _, token := range []string{"", "wrong", "fixture-admin"} {
				if configured && token == "fixture-admin" && method == "POST" {
					continue
				}
				req := httptest.NewRequest(method, "/api/admin/redemption-codes", nil)
				req.Header.Set("X-Admin-Token", token)
				req.Header.Set("Origin", "https://app.example")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != 404 || w.Header().Get("Allow") != "" {
					t.Fatal(method, configured, w.Code, w.Header())
				}
			}
		}
	}
}

func TestRedeemErrorLanguagesAndDefault(t *testing.T) {
	for _, lang := range []string{"omitted", "", "zh", "en", "zh-CN", "en-US"} {
		for _, code := range []string{"REDEEM_INVALID", "REDEEM_USED", "REDEEM_NOT_APPLICABLE", "REDEEM_RATE_LIMITED"} {
			_, mux := fixture(sbEnv(), func(*http.Request) (*http.Response, error) {
				return response(200, map[string]any{"ok": false, "code": code}), nil
			})
			body := map[string]any{"code": "KT0123456789AZ"}
			if lang != "omitted" {
				body["lang"] = lang
			}
			if code == "REDEEM_RATE_LIMITED" {
				for i := 0; i < 10; i++ {
					attempt := map[string]any{"code": "bad", "lang": body["lang"]}
					if lang == "omitted" {
						delete(attempt, "lang")
					}
					invoke(mux, "POST", "/api/redeem", attempt, "", "alice", "")
				}
			}
			w := invoke(mux, "POST", "/api/redeem", body, "", "alice", "")
			result := decoded(t, w)
			status := 409
			if code == "REDEEM_INVALID" {
				status = 400
			}
			if code == "REDEEM_RATE_LIMITED" {
				status = 429
			}
			message := core.String(result["error"])
			english := len(message) > 0 && !strings.ContainsAny(message, "兑换当前额度")
			if w.Code != status || result["code"] != code || message == "" || english != (core.LanguageForTag(lang) == core.English) {
				t.Fatal(lang, code, w.Code, result)
			}
		}
	}
	for _, lang := range []any{nil, 1, "fr", "zh--CN"} {
		_, mux := fixture(sbEnv(), func(*http.Request) (*http.Response, error) { t.Fatal("invalid language reached RPC"); return nil, nil })
		w := invoke(mux, "POST", "/api/redeem?lang=zh-CN", map[string]any{"code": "KT0123456789AZ", "lang": lang}, "", "alice", "")
		if w.Code != 400 || decoded(t, w)["code"] != "REDEEM_INVALID" || decoded(t, w)["error"] != "兑换码无效。" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
