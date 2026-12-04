package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func signedJWT(t *testing.T, algorithm string, claims map[string]any, secret string) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": algorithm, "typ": "JWT"})
	b, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func TestJWTAlgorithmSignatureAndTimeBoundaries(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	claims := map[string]any{"sub": "alice", "email": "alice@example.com", "exp": now.Unix() + 10}
	token := signedJWT(t, "HS256", claims, "test-secret")
	user, e := verifyJWT(token, "test-secret", now)
	if e != nil || user.ID != "alice" || user.Email != "alice@example.com" {
		t.Fatal(user, e)
	}
	if _, e = verifyJWT(token, "other-secret", now); e == nil {
		t.Fatal("invalid signature accepted")
	}
	if _, e = verifyJWT(token, "test-secret", now.Add(10*time.Second)); e == nil {
		t.Fatal("exact expiry accepted")
	}
	if _, e = verifyJWT(signedJWT(t, "none", claims, "test-secret"), "test-secret", now); e == nil {
		t.Fatal("algorithm confusion")
	}
	claims["nbf"] = now.Unix() + 1
	if _, e = verifyJWT(signedJWT(t, "HS256", claims, "test-secret"), "test-secret", now); e == nil {
		t.Fatal("future token accepted")
	}
	claims["nbf"] = now.Unix()
	claims["exp"] = "not-a-numeric-timestamp"
	if _, e = verifyJWT(signedJWT(t, "HS256", claims, "test-secret"), "test-secret", now); e == nil {
		t.Fatal("invalid timestamp accepted")
	}
}
func TestAuthPublicBoundaryAndCORS(t *testing.T) {
	called := 0
	app := &App{Root: t.TempDir(), Env: map[string]string{"SUPABASE_JWT_SECRET": "test-secret", "CORS_ORIGINS": "https://desk.example"}}
	handler := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		JSON(w, 200, map[string]any{"user": UserFrom(r.Context()).ID})
	}))
	call := func(method, path, token, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/api/config", "/api/picks", "/api/quotes", "/api/spark", "/api/market-heatmap", "/api/form4", "/api/analyst", "/api/connections/mcp/callback", "/api/connections/snaptrade/callback"} {
		if w := call("GET", path, "", ""); w.Code != 200 {
			t.Fatal("public GET blocked", path, w.Code)
		}
	}
	if w := call("POST", "/api/stripe/webhook", "", ""); w.Code != 200 {
		t.Fatal("raw webhook challenged")
	}
	for _, path := range []string{"/api/notes", "/api/journal", "/api/connections/providers", "/api/config/anything", "/api/config?route=/api/notes"} {
		w := call("GET", path, "", "")
		if path == "/api/config?route=/api/notes" {
			if w.Code != 200 {
				t.Fatal("public path query")
			}
			continue
		}
		if w.Code != 401 {
			t.Fatal("private route exposed", path, w.Code)
		}
	}
	if w := call("POST", "/api/config", "", ""); w.Code != 401 {
		t.Fatal("public path expanded to mutation")
	}
	token := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix()}, "test-secret")
	w := call("GET", "/api/notes", token, "https://desk.example")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "alice") || w.Header().Get("Access-Control-Allow-Origin") != "https://desk.example" || w.Header().Get("Access-Control-Allow-Credentials") != "true" || w.Header().Get("Access-Control-Expose-Headers") != "X-Request-Id" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	w = call("OPTIONS", "/api/notes", "", "https://desk.example")
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("preflight auth blocked")
	}
	w = call("GET", "/api/notes", token, "https://evil.example")
	if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("untrusted CORS origin echoed")
	}
	if called == 0 {
		t.Fatal("router never called")
	}
}

func TestCredentialedCORSUsesExactOriginsAndVariesAllResponses(t *testing.T) {
	const trusted = "https://app.example.com"
	for _, allowed := range []string{trusted, "capacitor://localhost", "", "*,null,capacitor://other"} {
		called := 0
		h := Handler(&App{Env: map[string]string{"CORS_ORIGINS": allowed}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called++
			JSON(w, 200, map[string]any{"public": true})
		}))
		for _, origin := range []string{trusted, "https://other.example.test", trusted + ".attacker.example", "https://example.test", "capacitor://localhost", "capacitor://other", "capacitor://localhost:123", "null", "*", ""} {
			for _, method := range []string{"GET", "OPTIONS"} {
				r := httptest.NewRequest(method, "/api/config", nil)
				r.Header.Set("Origin", origin)
				if method == "OPTIONS" {
					r.Header.Set("Access-Control-Request-Method", "POST")
					r.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
				}
				w := httptest.NewRecorder()
				before := called
				h.ServeHTTP(w, r)
				permitted := (allowed == trusted && origin == trusted) || (allowed == "capacitor://localhost" && origin == allowed)
				if permitted {
					if w.Header().Get("Access-Control-Allow-Origin") != origin || w.Header().Get("Access-Control-Allow-Credentials") != "true" {
						t.Fatal("trusted credentialed origin rejected", method, w.Header())
					}
				} else if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
					t.Fatal("untrusted origin received credential permission", allowed, origin, method, w.Header())
				}
				vary := strings.Join(w.Header().Values("Vary"), ",")
				if !strings.Contains(vary, "Origin") {
					t.Fatal("CORS response can contaminate another origin's cache entry")
				}
				if method == "OPTIONS" {
					expected := http.StatusForbidden
					if permitted {
						expected = http.StatusNoContent
					}
					if w.Code != expected || called != before || !strings.Contains(vary, "Access-Control-Request-Headers") || !strings.Contains(vary, "Access-Control-Request-Method") {
						t.Fatal("preflight bypassed the exact origin policy", w.Code, called, before, w.Header())
					}
				} else if w.Code != 200 {
					t.Fatal("CORS replaced public HTTP authentication semantics", w.Code)
				}
			}
		}
	}
}

type repeatedBody struct{ remaining int64 }

func (r *repeatedBody) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	for i := int64(0); i < n; i++ {
		p[i] = 'a'
	}
	r.remaining -= n
	return int(n), nil
}
func TestHTTPBodyLimitAndDecodeTrailingJSON(t *testing.T) {
	seen := false
	handler := Handler(&App{Root: t.TempDir(), Env: map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true"}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, e := io.Copy(io.Discard, r.Body)
		var limit *http.MaxBytesError
		if !errors.As(e, &limit) || limit.Limit != 1<<20 {
			t.Error("body was not bounded", e)
		}
		seen = true
		w.WriteHeader(413)
	}))
	r := httptest.NewRequest("POST", "/api/import", &repeatedBody{remaining: 51 << 20})
	r.Host = "127.0.0.1:3000"
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Origin", "http://127.0.0.1:5174")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if !seen || w.Code != 413 {
		t.Fatal(w.Code)
	}
	var value map[string]any
	r = httptest.NewRequest("POST", "/", strings.NewReader(`{"first":1}{"second":2}`))
	if Decode(r, &value) == nil {
		t.Fatal("trailing JSON accepted")
	}
	r = httptest.NewRequest("POST", "/", strings.NewReader(`{"n":0}`))
	if e := Decode(r, &value); e != nil || value["n"].(json.Number) != "0" {
		t.Fatal("zero value corrupted", value, e)
	}
}
func TestSSETokenAuthAndClientCancellation(t *testing.T) {
	secret := "test-secret"
	cancelled := make(chan struct{})
	handler := Handler(&App{Root: t.TempDir(), Env: map[string]string{"SUPABASE_JWT_SECRET": secret}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if UserFrom(r.Context()).ID != "alice" {
			t.Error("SSE user not authenticated")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if e := SSE(w, map[string]any{"text": "中文"}); e != nil {
			return
		}
		<-r.Context().Done()
		close(cancelled)
	}))
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	token := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix()}, secret)
	issue, _ := http.NewRequest("POST", server.URL+"/api/live/ticket", nil)
	issue.Header.Set("Authorization", "Bearer "+token)
	issued, e := server.Client().Do(issue)
	if e != nil {
		t.Fatal(e)
	}
	var ticket struct{ Ticket string }
	e = json.NewDecoder(issued.Body).Decode(&ticket)
	issued.Body.Close()
	if e != nil || issued.StatusCode != 200 || ticket.Ticket == "" {
		t.Fatal(issued.StatusCode, e)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/live?ticket="+ticket.Ticket, nil)
	res, e := server.Client().Do(req)
	if e != nil {
		t.Fatal(e)
	}
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.StatusCode)
	}
	data := make([]byte, 128)
	n, e := res.Body.Read(data)
	if e != nil || !strings.Contains(string(data[:n]), `data: {"text":"中文"}`) {
		t.Fatal(string(data[:n]), e)
	}
	cancel()
	res.Body.Close()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("client disconnect did not cancel backend work")
	}
}

func TestNotesImportEnvelopeAllowsEscapedContent(t *testing.T) {
	if bodyLimit("/api/notes/import") != 3<<20 {
		t.Fatal(bodyLimit("/api/notes/import"))
	}
	if bodyLimit("/api/research/run") != 1<<20 || bodyLimit("/api/chat") != 32<<20 {
		t.Fatal(bodyLimit("/api/research/run"), bodyLimit("/api/chat"))
	}
}

func TestStrategyVisibilityPatchPreflight(t *testing.T) {
	app := &App{Env: map[string]string{"CORS_ORIGINS": "https://desk.example"}}
	handler := Handler(app, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodOptions, "/api/strategies/c41-core-v2", nil)
	req.Header.Set("Origin", "https://desk.example")
	req.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent || !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Fatal(w.Code, w.Header())
	}
}
