package accounts

import (
	"net/http/httptest"
	"testing"

	"kairotrade/internal/core"
)

func TestAnonymousConnectionOwnerRequiresExplicitTrustedPreview(t *testing.T) {
	for _, tc := range []struct {
		mode, enabled, host, origin string
		allowed                     bool
	}{
		{"", "", "127.0.0.1:3000", localOrigin, false},
		{"production", "true", "127.0.0.1:3000", localOrigin, false},
		{"development", "", "127.0.0.1:3000", localOrigin, false},
		{"development", "true", "desk.example", localOrigin, false},
		{"development", "true", "127.0.0.1:3000", "https://attacker.example", false},
		{"development", "true", "127.0.0.1:3000", localOrigin, true},
	} {
		s := New(&core.App{Env: map[string]string{"NODE_ENV": tc.mode, "ALLOW_LOCAL_PREVIEW": tc.enabled}})
		r := httptest.NewRequest("POST", "/api/connections/mcp/webull/start", nil)
		r.Host, r.RemoteAddr = tc.host, "127.0.0.1:50000"
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		owner, _ := s.owner(w, r, true)
		if (owner != "") != tc.allowed || (len(w.Result().Cookies()) > 0) != tc.allowed {
			t.Fatal("anonymous owner boundary mismatch", tc, owner)
		}
	}
}

func TestAuthenticatedConnectionCookieUsesConfiguredHTTPS(t *testing.T) {
	// NODE_ENV omission must not downgrade a cookie on a configured HTTPS API.
	s := New(&core.App{Env: map[string]string{"PUBLIC_APP_URL": "https://desk.example", "PUBLIC_API_URL": "https://api.example"}})
	r := httptest.NewRequest("POST", "https://api.example/api/connections/mcp/webull/start", nil)
	r = r.WithContext(core.WithUser(r.Context(), core.User{ID: "alice"}))
	w := httptest.NewRecorder()
	owner, _ := s.owner(w, r, true)
	if owner != "user:alice" || len(w.Result().Cookies()) != 1 {
		t.Fatal("configured authenticated owner rejected", owner)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly {
		t.Fatal("HTTPS connection cookie lost security attributes")
	}
}
