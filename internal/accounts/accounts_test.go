package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"kairotrade/internal/core"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}
}
func fixture(env map[string]string, handler roundTripFunc) (*Service, *http.ServeMux) {
	preview := map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}
	for key, value := range env {
		preview[key] = value
	}
	a := &core.App{Env: preview, Client: &http.Client{Transport: handler}}
	s := New(a)
	mux := http.NewServeMux()
	s.Register(mux)
	return s, mux
}
func invoke(m *http.ServeMux, method, path string, b any, cookies string, user string, originHeader string) *httptest.ResponseRecorder {
	var reader io.Reader
	if b != nil {
		raw, _ := json.Marshal(b)
		reader = strings.NewReader(string(raw))
	}
	r := httptest.NewRequest(method, path, reader)
	r.Host = "127.0.0.1:3000"
	r.RemoteAddr = "127.0.0.1:50000"
	if cookies != "" {
		r.Header.Set("Cookie", cookies)
	}
	if originHeader != "" {
		r.Header.Set("Origin", originHeader)
	}
	if user != "" {
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: user}))
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}
func decoded(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("invalid JSON status%d: %v", w.Code, err)
	}
	return b
}
func cookiesFrom(w *httptest.ResponseRecorder) string {
	parts := []string{}
	for _, c := range w.Result().Cookies() {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}
func sbEnv() map[string]string {
	return map[string]string{"SUPABASE_URL": "https://database.example", "SUPABASE_SERVICE_ROLE_KEY": "test-service-key"}
}
func TestNoteNormalizationAndStableBytes(t *testing.T) {
	c := map[string]any{"symbol_raw": "BTCUSDT", "date": "261017", "direction": "做多", "entry_price": "64,200.5", "confidence": "4.4", "source": "web_form"}
	n, e := renderNote("alice", c, "  original\ntext  ", "")
	if e != nil {
		t.Fatal(e)
	}
	if n.fields["symbol"] != "BTC" || n.fields["date"] != "2026-10-17" || n.fields["entry_price"] != 64200.5 || n.fields["confidence"] != float64(4) {
		t.Fatal(n.fields)
	}
	fm, body, ok := parseMD(n.md)
	if !ok || body != "original\ntext" || fm["symbol"] != "BTC" {
		t.Fatalf("roundtrip: %v %v", ok, fm)
	}
	again, e := renderNote("alice", fm, body, "")
	if e != nil || again.hash != n.hash || again.key != n.key {
		t.Fatal("canonical bytes drift")
	}
	if _, e := validateNote(map[string]any{"symbol": "???", "date": "unknown", "source": "untrusted"}); e == nil {
		t.Fatal("invalid note accepted")
	}
	for raw, want := range map[string]string{"MES1!": "MES", "SOL(Solana)": "SOL", "ETHUSDC": "ETH"} {
		if normalizeSymbol(raw) != want {
			t.Fatal(raw)
		}
	}
}
func TestImportPricingBoundary(t *testing.T) {
	s := New(&core.App{Env: map[string]string{"NOTE_IMPORT_PROMPT_BOUND_MODEL": "deepseek-flash", "NOTE_IMPORT_MAX_PROMPT_TOKENS": "1048576"}})
	budget, err := s.planImport(1)
	if err != nil {
		t.Fatal(err)
	}
	budget.outputLimit = 1_000_000
	if got, err := budget.charge(1_000_000, 1_000_000); err != nil || got != 42 {
		t.Fatal(got, err)
	}
	if got, err := budget.charge(0, 0); err != nil || got != 1 {
		t.Fatal(got, err)
	}
}

func TestCreditHooksAndFreeBoundaries(t *testing.T) {
	mode := "free"
	calls := []string{}
	service, _ := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		var args map[string]any
		json.NewDecoder(r.Body).Decode(&args)
		if args["uid"] != "alice" {
			t.Fatal(args)
		}
		switch r.URL.Path {
		case "/rest/v1/rpc/reserve_usage":
			if args["maximum"] != float64(3) || args["daily_limit"] != float64(200) {
				t.Fatal(args)
			}
			if mode == "denied" {
				return response(200, map[string]any{"allowed": false, "balance": 0, "need": 3}), nil
			}
			return response(200, map[string]any{"allowed": true, "withinFree": mode == "free", "id": args["operation"], "maximum": 3, "state": "reserved"}), nil
		case "/rest/v1/rpc/start_usage":
			return response(200, true), nil
		case "/rest/v1/rpc/finish_usage":
			if args["outcome"] != "succeeded" || args["actual"] != float64(3) {
				t.Fatal(args)
			}
			charged := 0
			if mode == "paid" {
				charged = 3
			}
			return response(200, map[string]any{"settled": true, "charged": charged}), nil
		default:
			t.Fatal("non-atomic quota operation", r.URL.Path)
			return nil, nil
		}
	})
	ctx := core.WithUser(context.Background(), core.User{ID: "alice"})
	for _, value := range []string{"free", "denied", "paid"} {
		mode = value
		lease, decision, err := core.BeginUsage(ctx, service.app, "fixed", 0)
		if err != nil {
			t.Fatal(err)
		}
		if value == "denied" {
			if lease != nil || decision.Allowed || decision.Need != 3 {
				t.Fatal(decision)
			}
			continue
		}
		if !decision.Allowed || decision.WithinFree != (value == "free") {
			t.Fatal(decision)
		}
		settlement, err := lease.Complete(3)
		expected := 0
		if value == "paid" {
			expected = 3
		}
		if err != nil || settlement.Charged != expected {
			t.Fatal(settlement, err)
		}
	}
	before := len(calls)
	if _, _, err := core.BeginUsage(context.Background(), service.app, "fixed", 0); err == nil {
		t.Fatal("anonymous quota granted")
	}
	if len(calls) != before {
		t.Fatal("anonymous RPC")
	}
}

func TestQuestionReservationUsesExistingCallPrice(t *testing.T) {
	service, _ := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rest/v1/rpc/reserve_usage" {
			t.Fatal(r.URL.Path)
		}
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Fatal(err)
		}
		if args["uid"] != "alice" || args["usage_kind"] != "question" || args["maximum"] != float64(3) {
			t.Fatal(args)
		}
		return response(200, map[string]any{"allowed": true, "withinFree": true,
			"id": args["operation"], "maximum": 3, "state": "reserved"}), nil
	})
	reservation, err := service.reserveCredits(context.Background(), "alice", "question", 0)
	if err != nil || !reservation.Allowed || !reservation.WithinFree || reservation.Maximum != 3 {
		t.Fatal(reservation, err)
	}
}

func TestNotesAuthDedupeAndR2BeforeIndex(t *testing.T) {
	env := sbEnv()
	env["R2_ACCOUNT_ID"] = "test-account"
	env["R2_ACCESS_KEY_ID"] = "test-id"
	env["R2_SECRET_ACCESS_KEY"] = "test-secret"
	order := []string{}
	existing := []any{}
	s, m := fixture(env, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Host, "r2.cloudflarestorage.com") {
			order = append(order, "r2")
			if r.Method != "PUT" || !strings.HasPrefix(r.URL.EscapedPath(), "/trade-notes/notes/alice/") || !strings.Contains(r.Header.Get("Authorization"), "SignedHeaders=host;x-amz-content-sha256;x-amz-date") {
				t.Fatal("R2 signature/namespace")
			}
			data, _ := io.ReadAll(r.Body)
			if r.Header.Get("x-amz-content-sha256") != sha(string(data)) {
				t.Fatal("payload hash")
			}
			return response(200, nil), nil
		}
		if r.Method == "GET" {
			if r.URL.Query().Get("user_id") != "eq.alice" {
				t.Fatal("owner missing")
			}
			return response(200, existing), nil
		}
		order = append(order, "index")
		var row map[string]any
		json.NewDecoder(r.Body).Decode(&row)
		existing = []any{map[string]any{"body_hash": row["body_hash"]}}
		return response(200, []any{map[string]any{"id": "note-id", "r2_key": row["r2_key"]}}), nil
	})
	_ = s
	form := map[string]any{"type": "web_form", "symbol": "NVDA", "date": "2026-10-17", "note": "test note"}
	if w := invoke(m, "POST", "/api/notes/import", form, "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := invoke(m, "POST", "/api/notes/import", form, "", "alice", "")
	if w.Code != 201 || len(core.Array(decoded(t, w)["imported"])) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	if strings.Join(order, ",") != "r2,index" {
		t.Fatal(order)
	}
	w = invoke(m, "POST", "/api/notes/import", form, "", "alice", "")
	if w.Code != 400 || len(core.Array(decoded(t, w)["skipped"])) != 1 || len(order) != 2 {
		t.Fatal("dedupe failed")
	}
}
func TestR2FailureNeverWritesIndex(t *testing.T) {
	env := sbEnv()
	env["R2_ACCOUNT_ID"] = "test-account"
	env["R2_ACCESS_KEY_ID"] = "test-id"
	env["R2_SECRET_ACCESS_KEY"] = "test-secret"
	writes := 0
	s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Host, "r2.cloudflarestorage.com") {
			return response(503, nil), nil
		}
		writes++
		return response(200, []any{}), nil
	})
	n, _ := renderNote("alice", map[string]any{"symbol": "NVDA", "date": "2026-10-17", "source": "web_form"}, "note", "")
	if _, e := s.storeRendered(context.Background(), "alice", n); e == nil || writes != 0 {
		t.Fatal("index preceded durable note")
	}
}
func TestHistoryAggregateDoesNotExposeOwnerTrades(t *testing.T) {
	env := sbEnv()
	env["OWNER_USER_ID"] = "owner"
	s, _ := fixture(env, func(r *http.Request) (*http.Response, error) {
		var args map[string]any
		json.NewDecoder(r.Body).Decode(&args)
		if strings.HasSuffix(r.URL.Path, "get_recent_notes") {
			if args["uid"] != "alice" {
				t.Fatal("wrong private owner")
			}
			return response(200, []any{}), nil
		}
		return response(200, []any{map[string]any{"total": 4, "longs": 3, "shorts": 1, "wins": 2, "losses": 1, "entry_price": "private-price", "body": "private-note"}}), nil
	})
	block, e := s.app.HistoryBlock(core.WithLanguage(context.Background(), core.Chinese), "alice", "MES1!")
	if e != nil || !strings.Contains(block, "共 4 笔") || strings.Contains(block, "private-") {
		t.Fatal(block, e)
	}
}
func TestJournalOwnerFilterAndValidation(t *testing.T) {
	calls := 0
	_, m := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method == "GET" {
			if r.URL.Query().Get("user_id") != "eq.alice" || r.URL.Query().Get("limit") != "201" {
				t.Fatal(r.URL)
			}
			return response(200, []any{}), nil
		}
		if r.Method == "DELETE" {
			if r.URL.Query().Get("user_id") != "eq.alice" {
				t.Fatal("owner filter")
			}
			return response(200, []any{}), nil
		}
		var row map[string]any
		json.NewDecoder(r.Body).Decode(&row)
		if row["user_id"] != "alice" || row["symbol"] != "NVDA" {
			t.Fatal(row)
		}
		return response(201, []any{row}), nil
	})
	if w := invoke(m, "GET", "/api/journal?limit=999", nil, "", "alice", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := invoke(m, "POST", "/api/journal", map[string]any{"symbol": "nvda", "note": " note "}, "", "alice", ""); w.Code != 201 {
		t.Fatal(w.Code)
	}
	if w := invoke(m, "POST", "/api/journal", map[string]any{"symbol": "nvda", "note": "note", "entry_type": "order"}, "", "alice", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := invoke(m, "DELETE", "/api/journal/00000000-0000-4000-8000-000000000001", nil, "", "alice", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}
func TestStripeRawSignatureAndReplay(t *testing.T) {
	env := sbEnv()
	env["STRIPE_SECRET_KEY"] = "test-key"
	env["STRIPE_WEBHOOK_SECRET"] = "test-webhook"
	credited := false
	inserts := 0
	service, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Path != "/rest/v1/rpc/apply_stripe_payment" {
			t.Fatal("non-atomic payment operation", r.Method, r.URL.Path)
		}
		var args map[string]any
		json.NewDecoder(r.Body).Decode(&args)
		if args["uid"] != "alice" || args["event"] != "evt_1" || args["session"] != "cs_1" || args["pips"] != float64(300) {
			t.Fatal(args)
		}
		duplicate := credited
		if !credited {
			inserts++
			credited = true
		}
		return response(200, map[string]any{"idempotent": duplicate}), nil
	})
	now := time.Unix(2_000_000_000, 0)
	service.now = func() time.Time { return now }
	raw := `{ "id":"evt_1", "type":"checkout.session.completed","data":{"object":{"id":"cs_1","mode":"payment","payment_status":"paid","amount_total":3000,"currency":"cny","metadata":{"user_id":"alice","pack_id":"pack_300"}}}}`
	mac := hmac.New(sha256.New, []byte("test-webhook"))
	fmt.Fprintf(mac, "%d.%s", now.Unix(), raw)
	sig := fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil)))
	call := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/stripe/webhook", strings.NewReader(body))
		r.Header.Set("Stripe-Signature", sig)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call(strings.ReplaceAll(raw, " ", "")); w.Code != 400 {
		t.Fatal("reserialized body accepted")
	}
	if w := call(raw); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(raw); w.Code != 200 || decoded(t, w)["idempotent"] != true || inserts != 1 {
		t.Fatal("duplicate payment")
	}
	if validStripe([]byte(raw), sig, "test-webhook", now.Add(301*time.Second)) {
		t.Fatal("expired signature")
	}
}

func TestAIImportUsesFlashUsageAndChargesOnlyAfterFreeGrant(t *testing.T) {
	for _, free := range []bool{true, false} {
		env := sbEnv()
		env["DEEPSEEK_API_KEY"] = "test-model-key"
		env["NOTE_IMPORT_PROMPT_BOUND_MODEL"] = "deepseek-flash"
		env["NOTE_IMPORT_MAX_PROMPT_TOKENS"] = "1048576"
		settlements, modelCalls, reservations := 0, 0, 0
		_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
			var body map[string]any
			if r.Method == "POST" {
				json.NewDecoder(r.Body).Decode(&body)
			}
			switch r.URL.Path {
			case "/rest/v1/trade_notes":
				if r.Method == "GET" {
					return response(200, []any{}), nil
				}
				return response(200, []any{map[string]any{"id": "note-ai", "r2_key": "notes/alice/test.md"}}), nil
			case "/rest/v1/rpc/reserve_usage":
				reservations++
				if body["usage_kind"] != "note_import" || body["maximum"] != float64(10) {
					t.Fatal(body)
				}
				return response(200, map[string]any{"allowed": true, "withinFree": free, "id": body["operation"], "maximum": 10, "state": "reserved"}), nil
			case "/rest/v1/rpc/start_usage":
				return response(200, true), nil
			case "/rest/v1/rpc/finish_usage":
				if body["outcome"] != "succeeded" || body["actual"] != float64(9) {
					t.Fatal(body)
				}
				settlements++
				charged := 9
				if free {
					charged = 0
				}
				return response(200, map[string]any{"settled": true, "charged": charged}), nil
			case "/chat/completions":
				modelCalls++
				if reservations != 1 || body["model"] != "deepseek-flash" || body["max_tokens"] != float64(8192) || core.Object(body["response_format"])["type"] != "json_object" {
					t.Fatal(body)
				}
				notes := `{"notes":[{"symbol":"NVDA","date":"2026-10-17","entry_price":null,"body":"original note"}]}`
				return response(200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": notes}}}, "usage": map[string]any{"prompt_tokens": 1000000, "completion_tokens": 8192}}), nil
			default:
				t.Fatal("unexpected import path", r.URL.Path)
				return nil, nil
			}
		})
		out := invoke(mux, "POST", "/api/notes/import", map[string]any{"type": "freetext", "raw": "NVDA review 2026-10-17"}, "", "alice", "")
		charged := float64(9)
		if free {
			charged = 0
		}
		if out.Code != 201 || decoded(t, out)["charged"] != charged || settlements != 1 || modelCalls != 1 {
			t.Fatal(out.Code, out.Body.String(), settlements, modelCalls)
		}
	}
}

func TestAIImportChargesStoredChunksWhenLaterChunkFails(t *testing.T) {
	env := sbEnv()
	env["DEEPSEEK_API_KEY"] = "test-model-key"
	env["NOTE_IMPORT_PROMPT_BOUND_MODEL"] = "deepseek-flash"
	env["NOTE_IMPORT_MAX_PROMPT_TOKENS"] = "1048576"
	settled, released, modelCalls, stored := 0, 0, 0, 0
	_, mux := fixture(env, func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if r.Method == "POST" {
			json.NewDecoder(r.Body).Decode(&body)
		}
		switch r.URL.Path {
		case "/rest/v1/trade_notes":
			if r.Method == "GET" {
				return response(200, []any{}), nil
			}
			stored++
			return response(200, []any{map[string]any{"id": "note-ai", "r2_key": "notes/alice/test.md"}}), nil
		case "/rest/v1/rpc/reserve_usage":
			if body["maximum"] != float64(20) {
				t.Fatal(body)
			}
			return response(200, map[string]any{"allowed": true, "withinFree": false, "id": body["operation"], "maximum": 20, "state": "reserved"}), nil
		case "/rest/v1/rpc/start_usage":
			return response(200, true), nil
		case "/rest/v1/rpc/finish_usage":
			if body["outcome"] == "failed" {
				released++
			} else if body["outcome"] == "succeeded" && body["actual"] == float64(9) {
				settled++
			} else {
				t.Fatal(body)
			}
			return response(200, map[string]any{"settled": true, "charged": 9}), nil
		case "/chat/completions":
			modelCalls++
			if modelCalls == 2 {
				return response(400, map[string]any{"error": map[string]any{"message": "dummy chunk failure"}}), nil
			}
			notes := `{"notes":[{"symbol":"NVDA","date":"2026-10-17","entry_price":null,"body":"first chunk note"}]}`
			return response(200, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": notes}}}, "usage": map[string]any{"prompt_tokens": 1000000, "completion_tokens": 8192}}), nil
		default:
			t.Fatal("unexpected import path", r.URL.Path)
			return nil, nil
		}
	})
	rows := []string{"symbol,date,note"}
	for i := 0; i < 51; i++ {
		rows = append(rows, fmt.Sprintf("NVDA,2026-10-17,row %d", i))
	}
	out := invoke(mux, "POST", "/api/notes/import", map[string]any{"type": "csv", "raw": strings.Join(rows, "\n")}, "", "alice", "")
	body := decoded(t, out)
	errs, _ := body["errors"].([]any)
	if out.Code != 201 || body["charged"] != float64(9) || len(body["imported"].([]any)) != 1 || len(errs) != 1 ||
		settled != 1 || released != 0 || modelCalls != 2 || stored != 1 {
		t.Fatal(out.Code, out.Body.String(), settled, released, modelCalls, stored)
	}
	if e := errs[0].(map[string]any); e["input"] != "chunk 2" || e["message"] != "Not imported (row 51)" {
		t.Fatal(errs)
	}
}

func TestMCPRemoteMetadataCannotEscapeProviderDomains(t *testing.T) {
	calls := []string{}
	_, m := fixture(nil, func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Host)
		if r.URL.Path == "/mcp" {
			res := response(401, map[string]any{})
			res.Header.Set("WWW-Authenticate", `Bearer resource_metadata="https://internal.example/metadata"`)
			return res, nil
		}
		t.Fatal("untrusted discovery fetched")
		return nil, nil
	})
	w := invoke(m, "POST", "/api/connections/mcp/webull/start", nil, "", "", localOrigin)
	if w.Code != 502 || len(calls) != 1 || strings.Contains(w.Body.String(), "internal.example") {
		t.Fatal(w.Code, calls)
	}
}

func TestCanonicalNumberBytesMatchExistingNotes(t *testing.T) {
	for n, want := range map[float64]string{.0000001: "1e-7", .000001: "0.000001", 1e20: "100000000000000000000", 1e21: "1e+21", 0: "0"} {
		if got := numberString(n); got != want {
			t.Fatalf("%v formatted %q, want %q", n, got, want)
		}
	}
}

func TestCreditsResponseReportsAvailableReservedState(t *testing.T) {
	s, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/rest/v1/rpc/get_credit_state" {
			t.Fatal(r.URL.Path)
		}
		return response(200, map[string]any{"balance": 3, "balanceUnits": 30000000, "reservedUnits": 60000000,
			"unitVersion": 1, "currency": "CNY", "unitsPerYuan": 100000000,
			"freeDeepseekRemaining": 3, "freeQuestionsRemaining": 3, "dailyFreeQuestionsLimit": 5,
			"welcomeQuestionsRemaining": 98, "welcomeQuestionsLimit": 100, "reservedBalance": 6, "enabled": true}), nil
	})
	out := invoke(mux, "GET", "/api/credits", nil, "", "alice", "")
	value := decoded(t, out)
	if out.Code != 200 || value["enabled"] != true || value["balance"] != float64(3) || value["balanceUnits"] != float64(30000000) || value["reservedUnits"] != float64(60000000) || value["currency"] != "CNY" || value["freeModelRemaining"] != float64(3) || value["freeQuestionsRemaining"] != float64(3) || value["dailyFreeQuestionsLimit"] != float64(5) || value["welcomeQuestionsRemaining"] != float64(98) || value["welcomeQuestionsLimit"] != float64(100) {
		t.Fatal(out.Code, value)
	}
	for _, tc := range []struct{ now, reset string }{
		{"2026-10-21T23:59:59Z", "2026-10-22T00:00:00Z"},
		{"2026-10-22T00:00:00Z", "2026-10-23T00:00:00Z"},
		{"2026-12-31T18:00:00-08:00", "2027-01-02T00:00:00Z"},
		{"2026-03-08T01:59:59-08:00", "2026-03-09T00:00:00Z"},
	} {
		s.now = func() time.Time {
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			return now
		}
		out := invoke(mux, "GET", "/api/credits", nil, "", "alice", "")
		if value := decoded(t, out); out.Code != 200 || value["freeResetAt"] != tc.reset {
			t.Fatal(tc, out.Code, value)
		}
	}
}

func TestCreditsDailyLimitTransition(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		remaining, limit, status int
	}{
		{"new limit", 3, 5, 200},
		{"new limit full", 5, 5, 200},
		{"new limit exhausted", 0, 5, 200},
		{"migration pending", 7, 10, 200},
		{"migration pending full", 10, 10, 200},
		{"above new limit", 6, 5, 503},
		{"above legacy limit", 11, 10, 503},
		{"unsupported limit", 3, 6, 503},
		{"negative remaining", -1, 5, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, mux := fixture(sbEnv(), func(r *http.Request) (*http.Response, error) {
				return response(200, map[string]any{"balanceUnits": 0, "reservedUnits": 0,
					"unitVersion": 1, "currency": "CNY", "unitsPerYuan": 100000000,
					"freeDeepseekRemaining": 200, "freeQuestionsRemaining": tc.remaining,
					"dailyFreeQuestionsLimit": tc.limit, "welcomeQuestionsRemaining": 100,
					"welcomeQuestionsLimit": 100, "enabled": true}), nil
			})
			out := invoke(mux, "GET", "/api/credits", nil, "", "alice", "")
			value := decoded(t, out)
			if out.Code != tc.status {
				t.Fatal(out.Code, value)
			}
			if tc.status == 200 && (value["dailyFreeQuestionsLimit"] != float64(tc.limit) || value["freeQuestionsRemaining"] != float64(tc.remaining)) {
				t.Fatal(value)
			}
		})
	}
}

func TestSkippedRangeSpansToEnd(t *testing.T) {
	// Chunk 2 of 4 failing over 170 rows: chunks 2-4, rows 51-170.
	if got := skippedRange("chunk", 2, 4, core.English) + " / " + skippedRange("row", 51, 170, core.English); got != "chunks 2-4 / rows 51-170" {
		t.Fatal(got)
	}
}
