package localmodel

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func localService(t *testing.T) *Service {
	t.Helper()
	app := &core.App{Root: t.TempDir(), Env: map[string]string{"KAIRO_LOCAL_SUBSCRIPTIONS": "true", "NODE_ENV": "development", "HOST": "127.0.0.1", "PORT": "3000"}}
	return New(app)
}
func localRequest(method, path, owner string) *http.Request {
	r := httptest.NewRequest(method, "http://127.0.0.1:3000"+path, nil)
	r.RemoteAddr = "127.0.0.1:54321"
	if method == "POST" {
		r.Header.Set("Origin", "http://127.0.0.1:5174")
	}
	if owner != "" {
		r = r.WithContext(core.WithUser(r.Context(), core.User{ID: owner}))
	}
	return r
}

func TestStatusReasonHasStableCode(t *testing.T) {
	s := localService(t)
	w := httptest.NewRecorder()
	s.status(w, localRequest("GET", "/api/local-model/status", ""))
	var unauthenticated map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &unauthenticated); err != nil {
		t.Fatal(err)
	}
	if w.Code != 401 || unauthenticated["code"] != "AUTH_REQUIRED" {
		t.Fatal(w.Code, unauthenticated)
	}
	for _, tc := range []struct {
		name, code string
		credential *Credential
		corrupt    bool
	}{
		{name: "not signed in", code: "LOCAL_SIGN_IN_REQUIRED"},
		{name: "missing grant", code: "LOCAL_SIGN_IN_REQUIRED", credential: &Credential{Owner: "alice", ClientID: "client", Subject: "subject"}},
		{name: "storage failure", code: "LOCAL_STORAGE_UNAVAILABLE", corrupt: true},
		{name: "connected", credential: &Credential{Owner: "alice", ClientID: "client", Subject: "subject", Scope: scope, RefreshToken: "private-refresh"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := localService(t)
			if tc.credential != nil || tc.corrupt {
				credential := tc.credential
				if credential == nil {
					credential = &Credential{Owner: "alice", ClientID: "client", Subject: "subject"}
				}
				if err := s.write("alice", credential); err != nil {
					t.Fatal(err)
				}
				if tc.corrupt {
					if err := os.WriteFile(s.credentialPath("alice"), []byte("private-corrupt-data"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			w := httptest.NewRecorder()
			s.status(w, localRequest("GET", "/api/local-model/status", "alice"))
			var value map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
				t.Fatal(err)
			}
			if w.Code != 200 || strings.Contains(w.Body.String(), "private-") {
				t.Fatal(w.Code, value)
			}
			if tc.code == "" {
				if value["connected"] != true || value["reason"] != "" || value["code"] != nil {
					t.Fatal(value)
				}
			} else if value["code"] != tc.code || value["reason"] == "" || value["connected"] != false || value["available"] != true {
				t.Fatal(value)
			}
			if tc.corrupt {
				reconnect := httptest.NewRecorder()
				s.connect(reconnect, localRequest("POST", "/api/local-model/connect", "alice"))
				if reconnect.Code != 200 || !strings.Contains(reconnect.Body.String(), "authorizationUrl") {
					t.Fatal(reconnect.Code, reconnect.Body.String())
				}
			}
		})
	}
}
func signedID(t *testing.T, key *rsa.PrivateKey, kid, clientID, nonce string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": kid, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": issuer, "aud": clientID, "sub": "subject-a", "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()})
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	h := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}
func jwks(key *rsa.PrivateKey) string {
	n := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes())
	b, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "test-key", "alg": "RS256", "use": "sig", "n": n, "e": e}}})
	return string(b)
}

func TestLocalGateRejectsSharedAndRemoteRequests(t *testing.T) {
	s := localService(t)
	cases := []struct {
		name   string
		change func(*http.Request)
	}{
		{"production", func(r *http.Request) { s.App.Env["NODE_ENV"] = "production" }},
		{"remote", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1234" }},
		{"public host", func(r *http.Request) { r.Host = "app.example.com" }},
		{"foreign origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }},
		{"missing mutation origin", func(r *http.Request) { r.Header.Del("Origin") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.App.Env["NODE_ENV"] = "development"
			r := localRequest("POST", "/api/local-model/connect", "alice")
			tc.change(r)
			w := httptest.NewRecorder()
			s.connect(w, r)
			if w.Code != 403 {
				t.Fatalf("expected 403, got %d", w.Code)
			}
		})
	}
}

func TestOAuthPKCEIdentityAndOwnerIsolation(t *testing.T) {
	s := localService(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.connect(w, localRequest("POST", "/api/local-model/connect", "alice"))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var connected struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &connected); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(connected.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme+"://"+u.Host+u.Path != authorizeURL || q.Get("client_id") != "dynamic_agent_client" || q.Get("resource") != resource || q.Get("redirect_uri") != "http://127.0.0.1:3000/api/local-model/callback" || q.Get("id_token_hint") != "" {
		t.Fatal("incorrect authorization URL")
	}
	if !strings.HasPrefix(q.Get("ext_agent_host_id"), "urn:uuid:") || q.Get("code_challenge_method") != "S256" {
		t.Fatal("missing host ID or PKCE")
	}
	p := s.pending[q.Get("state")]
	h := sha256.Sum256([]byte(p.Verifier))
	if q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(h[:]) || q.Get("nonce") != p.Nonce {
		t.Fatal("incorrect PKCE or nonce")
	}
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case tokenURL:
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("code_verifier") != p.Verifier || r.Form.Get("redirect_uri") != p.RedirectURI || r.Form.Get("client_id") != "oaiapp_test" {
				t.Fatal("incorrect token exchange")
			}
			b, _ := json.Marshal(map[string]any{"access_token": "access-a", "refresh_token": "refresh-a", "id_token": signedID(t, key, "test-key", "oaiapp_test", p.Nonce), "token_type": "Bearer", "scope": scope, "expires_in": 3600})
			return reply(string(b)), nil
		case jwksURL:
			return reply(jwks(key)), nil
		default:
			t.Fatal("unexpected endpoint", r.URL)
			return nil, fmt.Errorf("unexpected endpoint")
		}
	})}
	callback := "/api/local-model/callback?state=" + url.QueryEscape(p.State) + "&code=once&client_id=oaiapp_test"
	callbackRequest := localRequest("GET", callback, "")
	callbackRequest.Header.Set("Sec-Fetch-Site", "cross-site")
	callbackRequest.Header.Set("Sec-Fetch-Mode", "navigate")
	w = httptest.NewRecorder()
	s.callback(w, callbackRequest)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "connected") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.callback(w, localRequest("GET", callback, ""))
	if w.Code != 400 {
		t.Fatal("callback replay was accepted")
	}
	status := httptest.NewRecorder()
	s.status(status, localRequest("GET", "/api/local-model/status", "bob"))
	if strings.Contains(status.Body.String(), `"connected":true`) {
		t.Fatal("connection crossed KairoTrade owners")
	}
	status = httptest.NewRecorder()
	s.status(status, localRequest("GET", "/api/local-model/status", "alice"))
	if !strings.Contains(status.Body.String(), `"connected":true`) {
		t.Fatal("owner lost connection", status.Body.String())
	}
	info, err := os.Stat(s.credentialPath("alice"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential permissions")
	}
}

func TestDisconnectWinsOverInFlightCallback(t *testing.T) {
	s := localService(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.connect(w, localRequest("POST", "/api/local-model/connect", "alice"))
	var out struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	u, _ := url.Parse(out.AuthorizationURL)
	p := s.pending[u.Query().Get("state")]
	entered := make(chan struct{})
	release := make(chan struct{})
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == jwksURL {
			return reply(jwks(key)), nil
		}
		close(entered)
		<-release
		b, _ := json.Marshal(map[string]any{"access_token": "a", "refresh_token": "r", "id_token": signedID(t, key, "test-key", "oaiapp_test", p.Nonce), "token_type": "Bearer", "scope": scope, "expires_in": 3600})
		return reply(string(b)), nil
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.callback(httptest.NewRecorder(), localRequest("GET", "/api/local-model/callback?state="+p.State+"&code=x&client_id=oaiapp_test", ""))
	}()
	<-entered
	w = httptest.NewRecorder()
	s.disconnect(w, localRequest("POST", "/api/local-model/disconnect", "alice"))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	close(release)
	<-done
	if cred, _ := s.read("alice"); cred != nil {
		t.Fatal("late callback reconnected after disconnect")
	}
}

func TestOAuthRejectsScopeNonceAndSignature(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for _, tc := range []struct {
		name, scope, nonce string
		signing            *rsa.PrivateKey
	}{
		{"scope", "openid profile", "correct", key},
		{"nonce", scope, "wrong", key},
		{"signature", scope, "correct", other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := localService(t)
			w := httptest.NewRecorder()
			s.connect(w, localRequest("POST", "/api/local-model/connect", "alice"))
			var out struct {
				AuthorizationURL string `json:"authorizationUrl"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &out)
			u, _ := url.Parse(out.AuthorizationURL)
			p := s.pending[u.Query().Get("state")]
			nonce := p.Nonce
			if tc.nonce == "wrong" {
				nonce = "wrong"
			}
			s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == jwksURL {
					return reply(jwks(key)), nil
				}
				b, _ := json.Marshal(map[string]any{"access_token": "a", "refresh_token": "r", "id_token": signedID(t, tc.signing, "test-key", "oaiapp_test", nonce), "token_type": "Bearer", "scope": tc.scope, "expires_in": 3600})
				return reply(string(b)), nil
			})}
			w = httptest.NewRecorder()
			s.callback(w, localRequest("GET", "/api/local-model/callback?state="+p.State+"&code=x&client_id=oaiapp_test", ""))
			if cred, _ := s.read("alice"); cred != nil {
				t.Fatal("invalid OAuth result stored")
			}
		})
	}
}

func TestRefreshAndStreamRequireCompletionWithoutTools(t *testing.T) {
	s := localService(t)
	cred := &Credential{Owner: "alice", Subject: "subject-a", ClientID: "oaiapp_test", AccessToken: "old", RefreshToken: "refresh-old", Scope: scope, ExpiresAt: time.Now().Add(-time.Minute)}
	if err := s.write("alice", cred); err != nil {
		t.Fatal(err)
	}
	requests := 0
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		switch r.URL.String() {
		case tokenURL:
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("refresh_token") != "refresh-old" || r.Form.Get("scope") != "" {
				t.Fatal("incorrect refresh")
			}
			return reply(`{"access_token":"new","refresh_token":"refresh-new","token_type":"Bearer","scope":"chatgpt.tokens.use.direct","expires_in":3600}`), nil
		case modelsURL:
			if r.Header.Get("Authorization") != "Bearer new" {
				t.Fatal("old token used")
			}
			return reply(`{"models":[{"slug":"test-model","visibility":"list"}]}`), nil
		case responseURL:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["model"] != "test-model" || body["store"] != false || body["stream"] != true || body["tools"] != nil || body["previous_response_id"] != nil {
				t.Fatal("unsafe Responses request", body)
			}
			return reply("data: {\"type\":\"response.output_text.delta\",\"delta\":\"answer\"}\n\ndata: {\"type\":\"response.completed\"}\n\n"), nil
		}
		return nil, fmt.Errorf("unexpected endpoint")
	})}
	var text strings.Builder
	if err := s.Stream(context.Background(), "alice", "instructions", []any{map[string]any{"role": "user", "content": "question"}}, func(delta string) error { _, e := text.WriteString(delta); return e }); err != nil {
		t.Fatal(err)
	}
	if text.String() != "answer" || requests != 3 {
		t.Fatal("stream result", text.String(), requests)
	}
	saved, err := s.read("alice")
	if err != nil || saved.RefreshToken != "refresh-new" {
		t.Fatal("rotating refresh token was not saved", err)
	}
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == modelsURL {
			return reply(`{"models":[{"slug":"test-model","visibility":"list"}]}`), nil
		}
		return reply("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"), nil
	})}
	called := false
	if err := s.Stream(context.Background(), "alice", "instructions", nil, func(string) error { called = true; return nil }); err == nil || called {
		t.Fatal("partial stream accepted")
	}
}

func TestCanceledInferenceStopsWithoutCompletion(t *testing.T) {
	s := localService(t)
	if err := s.write("alice", &Credential{Owner: "alice", Subject: "subject-a", ClientID: "oaiapp_test", AccessToken: "access", RefreshToken: "refresh", Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == modelsURL {
			return reply(`{"models":[{"slug":"test-model","visibility":"list"}]}`), nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Stream(ctx, "alice", "", nil, func(string) error { return nil }); err == nil {
		t.Fatal("canceled inference succeeded")
	}
}

func TestDisconnectRevokesAndClearsLocalSession(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint string
		revoked        bool
	}{
		{"success", "https://auth.openai.com/api/accounts/oauth/revoke", true},
		{"untrusted discovery", "https://evil.example/revoke", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := localService(t)
			if err := s.write("alice", &Credential{Owner: "alice", Subject: "subject-a", ClientID: "oaiapp_test", RefreshToken: "refresh-a", Scope: scope}); err != nil {
				t.Fatal(err)
			}
			revokeCalls := 0
			s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case discoveryURL:
					b, _ := json.Marshal(map[string]any{"issuer": issuer, "revocation_endpoint": tc.endpoint})
					return reply(string(b)), nil
				case "https://auth.openai.com/api/accounts/oauth/revoke":
					revokeCalls++
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					if r.Form.Get("token") != "refresh-a" || r.Form.Get("token_type_hint") != "refresh_token" || r.Form.Get("client_id") != "oaiapp_test" {
						t.Fatal("incorrect revocation request")
					}
					return reply(""), nil
				default:
					t.Fatal("revocation escaped trusted issuer", r.URL)
					return nil, fmt.Errorf("unexpected endpoint")
				}
			})}
			w := httptest.NewRecorder()
			s.disconnect(w, localRequest("POST", "/api/local-model/disconnect", "alice"))
			var result struct {
				OK      bool `json:"ok"`
				Revoked bool `json:"revoked"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if w.Code != 200 || !result.OK || result.Revoked != tc.revoked || (revokeCalls == 1) != tc.revoked {
				t.Fatal("incorrect disconnect result", w.Code, w.Body.String(), revokeCalls)
			}
			if cred, _ := s.read("alice"); cred != nil {
				t.Fatal("local session survived disconnect")
			}
		})
	}
}

func TestDisconnectCancelsActiveInference(t *testing.T) {
	s := localService(t)
	if err := s.write("alice", &Credential{Owner: "alice", Subject: "subject-a", ClientID: "oaiapp_test", AccessToken: "access", RefreshToken: "refresh", Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case modelsURL:
			return reply(`{"models":[{"slug":"test-model","visibility":"list"}]}`), nil
		case responseURL:
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		case discoveryURL:
			return reply(`{"issuer":"https://auth.openai.com","revocation_endpoint":"https://auth.openai.com/api/accounts/oauth/revoke"}`), nil
		case "https://auth.openai.com/api/accounts/oauth/revoke":
			return reply(""), nil
		}
		return nil, fmt.Errorf("unexpected endpoint")
	})}
	delivered := false
	done := make(chan error, 1)
	go func() {
		done <- s.Stream(context.Background(), "alice", "", nil, func(string) error { delivered = true; return nil })
	}()
	<-entered
	w := httptest.NewRecorder()
	s.disconnect(w, localRequest("POST", "/api/local-model/disconnect", "alice"))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	select {
	case err := <-done:
		if err == nil || delivered {
			t.Fatal("inference survived disconnect", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect did not cancel inference")
	}
}

func TestDisconnectCancelsRefreshBeforeCredentialsRotate(t *testing.T) {
	s := localService(t)
	if err := s.write("alice", &Credential{Owner: "alice", Subject: "subject-a", ClientID: "oaiapp_test", AccessToken: "old", RefreshToken: "refresh-old", Scope: scope, ExpiresAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case tokenURL:
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		case discoveryURL:
			return reply(`{"issuer":"https://auth.openai.com","revocation_endpoint":"https://auth.openai.com/api/accounts/oauth/revoke"}`), nil
		case "https://auth.openai.com/api/accounts/oauth/revoke":
			return reply(""), nil
		}
		return nil, fmt.Errorf("unexpected endpoint")
	})}
	done := make(chan error, 1)
	go func() { done <- s.Stream(context.Background(), "alice", "", nil, func(string) error { return nil }) }()
	<-entered
	w := httptest.NewRecorder()
	s.disconnect(w, localRequest("POST", "/api/local-model/disconnect", "alice"))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("refresh survived disconnect")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect blocked behind refresh")
	}
	if cred, _ := s.read("alice"); cred != nil {
		t.Fatal("refresh restored disconnected credentials")
	}
}

func TestDisabledSubscriptionsRegisterNoRoutes(t *testing.T) {
	s := New(&core.App{Env: map[string]string{}})
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/local-model/status", nil))
	if w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestSubscriptionErrorsHaveStableCodes(t *testing.T) {
	s := localService(t)
	for _, handler := range []func(http.ResponseWriter, *http.Request){s.connect, s.disconnect, s.connectClaude, s.disconnectClaude} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest("POST", "http://remote.example/api/local-model/connect", nil))
		if w.Code != 403 || !strings.Contains(w.Body.String(), `"code":"LOCAL_PROVIDER_DISABLED"`) || strings.Contains(w.Body.String(), "disabled") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
