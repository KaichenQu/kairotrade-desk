package localmodel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"kairotrade/internal/core"
)

func TestSignInFailuresAreActionableAndOwnerScoped(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	kinds := map[string]string{"denied": "authorization:access_denied", "exchange": "token_exchange:invalid_grant", "timeout": "token_exchange:timeout", "permission": "plan_permission_missing", "incomplete": "incomplete_callback"}
	for _, mode := range []string{"denied", "exchange", "timeout", "permission", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			logs.Reset()
			s := localService(t)
			s.connect(httptest.NewRecorder(), localRequest("POST", "/api/local-model/connect?lang=zh", "alice"))
			var p pending
			for _, attempt := range s.pending {
				p = attempt
			}
			calls := 0
			s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if mode == "timeout" {
					return nil, context.DeadlineExceeded
				}
				if mode == "exchange" {
					response := reply(`{"error":"invalid_grant","error_description":"secret-provider-description"}`)
					response.StatusCode = http.StatusBadRequest
					return response, nil
				}
				return reply(`{"scope":"openid","access_token":"secret-token"}`), nil
			})}
			query := url.Values{"state": {p.State}, "code": {"secret-code"}, "client_id": {"oaiapp_fixture"}}
			want := "未包含订阅使用权限"
			switch mode {
			case "denied":
				query.Set("error", "access_denied")
				query.Set("error_description", "secret-provider-description")
				want = "授权未通过"
			case "exchange":
				want = "授权码无效"
			case "timeout":
				want = "连接授权服务超时"
			case "incomplete":
				query.Del("client_id")
				want = "授权回调缺少必要信息"
			}
			page := httptest.NewRecorder()
			s.callback(page, localRequest("GET", "/api/local-model/callback?"+query.Encode(), ""))
			if !strings.Contains(page.Body.String(), want) || strings.Contains(page.Body.String(), "window.close") || page.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal("failure is missing an actionable diagnostic", page.Body.String())
			}
			for _, owner := range []string{"alice", "bob"} {
				status := httptest.NewRecorder()
				s.status(status, localRequest("GET", "/api/local-model/status?lang=zh", owner))
				if strings.Contains(status.Body.String(), want) != (owner == "alice") {
					t.Fatal("diagnostic owner mismatch", owner, status.Body.String())
				}
				for _, secret := range []string{"secret-provider-description", "secret-token", "secret-code", p.State, p.Verifier} {
					if strings.Contains(page.Body.String()+status.Body.String(), secret) {
						t.Fatal("credential or raw provider text leaked")
					}
				}
			}
			if (mode == "denied" || mode == "incomplete") && calls != 0 {
				t.Fatal("exchanged an invalid callback")
			}
			// The diagnosis lives in one log line with fixed fields only: no owner, state, token or provider text.
			var line map[string]any
			if err := json.Unmarshal(logs.Bytes(), &line); err != nil || bytes.Count(logs.Bytes(), []byte("\n")) != 1 {
				t.Fatal("expected one JSON log line", err, logs.String())
			}
			if line["msg"] != "local_signin_failed" || line["kind"] != kinds[mode] || len(line) != 4 || line["time"] == nil || line["level"] != "WARN" {
				t.Fatal("unexpected sign-in log line", line)
			}
		})
	}
}

func TestInvalidGrantRetainsRegistrationAndRequiresFreshAuthorization(t *testing.T) {
	s := localService(t)
	begin := func(service *Service, owner string) (url.Values, pending) {
		w := httptest.NewRecorder()
		service.connect(w, localRequest("POST", "/api/local-model/connect", owner))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var value struct {
			AuthorizationURL string `json:"authorizationUrl"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(value.AuthorizationURL)
		return u.Query(), service.pending[u.Query().Get("state")]
	}
	first, p := begin(s, "alice")
	var exchanges int
	s.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		exchanges++
		if saved, err := s.readRegistration("alice"); err != nil || saved != "oaiapp_issued" {
			t.Fatal("registration was not retained before token exchange", err)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("redirect_uri") != first.Get("redirect_uri") || r.Form.Get("client_id") != "oaiapp_issued" || base64.RawURLEncoding.EncodeToString(challenge[:]) != first.Get("code_challenge") {
			t.Fatal("exchange did not match original authorization parameters")
		}
		response := reply(`{"error":"invalid_grant"}`)
		response.StatusCode = 400
		return response, nil
	})}
	callback := "/api/local-model/callback?state=" + p.State + "&code=first-code&client_id=oaiapp_issued"
	s.callback(httptest.NewRecorder(), localRequest("GET", callback, ""))
	s.callback(httptest.NewRecorder(), localRequest("GET", callback, ""))
	if exchanges != 1 {
		t.Fatal("authorization code was submitted more than once", exchanges)
	}
	if cred, _ := s.read("alice"); cred != nil {
		t.Fatal("registration was mistaken for a working connection")
	}
	if !s.signIns["alice"].Retryable {
		t.Fatal("invalid_grant did not request fresh authorization")
	}
	s.cancelSignIn(httptest.NewRecorder(), localRequest("POST", "/api/local-model/cancel", "alice"))
	restarted := New(s.App)
	second, next := begin(restarted, "alice")
	if second.Get("client_id") != "oaiapp_issued" || second.Get("agent_name_hint") != "" || first.Get("ext_agent_host_id") != second.Get("ext_agent_host_id") {
		t.Fatal("restart registered a new client instead of reauthorizing")
	}
	for _, field := range []string{"state", "nonce", "code_challenge"} {
		if first.Get(field) == second.Get(field) {
			t.Fatal("retry reused an authorization parameter", field)
		}
	}
	other, _ := begin(restarted, "bob")
	if other.Get("client_id") != "dynamic_agent_client" {
		t.Fatal("registration crossed owners")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	restarted.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == jwksURL {
			return reply(jwks(key)), nil
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("client_id") != "oaiapp_issued" || r.Form.Get("code") != "fresh-code" || r.Form.Get("code_verifier") != next.Verifier || r.Form.Get("redirect_uri") != next.RedirectURI {
			t.Fatal("reauthorization used stale exchange parameters")
		}
		body, _ := json.Marshal(map[string]any{"access_token": "fixture-access", "refresh_token": "fixture-refresh", "id_token": signedID(t, key, "test-key", "oaiapp_issued", next.Nonce), "scope": scope, "expires_in": 3600, "token_type": "Bearer"})
		return reply(string(body)), nil
	})}
	// Returning authorization may omit client_id; use the pending registration.
	restarted.callback(httptest.NewRecorder(), localRequest("GET", "/api/local-model/callback?state="+next.State+"&code=fresh-code", ""))
	if credential, err := restarted.read("alice"); err != nil || credential.ClientID != "oaiapp_issued" {
		t.Fatal("fresh authorization could not finish", err)
	}
	if info, err := os.Stat(restarted.registrationPath("alice")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("registration permissions", err)
	}
	restarted.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == discoveryURL {
			return reply(`{"issuer":"https://auth.openai.com","revocation_endpoint":"https://auth.openai.com/api/accounts/oauth/revoke"}`), nil
		}
		return reply(`{}`), nil
	})}
	restarted.disconnect(httptest.NewRecorder(), localRequest("POST", "/api/local-model/disconnect", "alice"))
	if _, err := restarted.readRegistration("alice"); !os.IsNotExist(err) {
		t.Fatal("explicit logout retained registration", err)
	}
}

func TestCancelledReauthorizationPreservesExistingConnection(t *testing.T) {
	s := localService(t)
	credential := &Credential{Owner: "alice", Subject: "original-subject", ClientID: "oaiapp_original", AccessToken: "original-access", RefreshToken: "original-refresh", Scope: scope, ExpiresAt: time.Now().Add(time.Hour)}
	if err := s.write("alice", credential); err != nil {
		t.Fatal(err)
	}
	s.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("cancel must not contact provider or revoke existing grant")
		return nil, fmt.Errorf("unexpected request")
	})}
	s.connect(httptest.NewRecorder(), localRequest("POST", "/api/local-model/connect", "alice"))
	status := httptest.NewRecorder()
	s.status(status, localRequest("GET", "/api/local-model/status", "alice"))
	var value map[string]any
	_ = json.Unmarshal(status.Body.Bytes(), &value)
	if value["connected"] != true || value["signInStatus"] != "pending" {
		t.Fatal("pending reauthorization lost existing grant", value)
	}
	s.cancelSignIn(httptest.NewRecorder(), localRequest("POST", "/api/local-model/cancel", "bob"))
	if len(s.pending) != 1 {
		t.Fatal("another owner cancelled sign-in")
	}
	var old pending
	for _, p := range s.pending {
		old = p
	}
	s.cancelSignIn(httptest.NewRecorder(), localRequest("POST", "/api/local-model/cancel", "alice"))
	s.failSignIn(httptest.NewRecorder(), old, "test", core.Copy("stale attempt", "stale attempt"))
	if len(s.pending) != 0 || len(s.signIns) != 0 {
		t.Fatal("late callback restored cancelled attempt")
	}
	current, err := s.read("alice")
	if err != nil || current.AccessToken != credential.AccessToken || current.RefreshToken != credential.RefreshToken || current.ClientID != credential.ClientID || !current.ExpiresAt.Equal(credential.ExpiresAt) {
		t.Fatal("cancelling removed or changed previous credentials", err)
	}
}

func TestOAuthErrorDescriptionsNeverBecomeDiagnosticCodes(t *testing.T) {
	s := localService(t)
	s.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		response := reply(`{"error":{"code":"secret-code","message":"secret-description"}}`)
		response.StatusCode = 403
		return response, nil
	})}
	err := s.postForm(context.Background(), tokenURL, url.Values{}, &tokenResponse{})
	kind, message := signInRequestFailure("token_exchange", err)
	if !strings.Contains(message.Error(), "HTTP 403") || strings.Contains(message.Error(), "secret") {
		t.Fatal("unsafe provider diagnostic", message)
	}
	// The logged kind keeps the stage and only a recognized protocol code.
	if kind != "token_exchange:provider_error" {
		t.Fatal("unexpected logged kind", kind)
	}
}
