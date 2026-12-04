package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGuestMarketAccessKeepsAccountActionsPrivate(t *testing.T) {
	const secret = "dummy-secret"
	app := &App{Env: map[string]string{"NODE_ENV": "production", "SUPABASE_JWT_SECRET": secret}}
	called := false
	h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	for _, path := range []string{"/api/config", "/api/picks", "/api/quotes", "/api/hot", "/api/watch-picks", "/api/spark", "/api/market-heatmap", "/api/bars", "/api/news", "/api/news/stream", "/api/disclosures", "/api/macro", "/api/filings", "/api/sentiment"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			t.Run(method+path, func(t *testing.T) {
				called = false
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				if w.Code != http.StatusOK || !called {
					t.Fatal("guest market read denied", w.Code, called)
				}
			})
		}
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/research/capabilities"}, {"POST", "/api/research/run"},
		{"POST", "/api/chat"}, {"POST", "/api/translate"}, {"POST", "/api/llm-test"},
		{"GET", "/api/ai-signals"}, {"GET", "/api/intraday-signals"},
		{"GET", "/api/live"}, {"GET", "/api/token"}, {"GET", "/api/listing"},
		{"GET", "/api/credits"}, {"GET", "/api/journal"}, {"POST", "/api/journal"}, {"GET", "/api/journal/stats"},
		{"GET", "/api/notes"}, {"GET", "/api/connections/providers"},
		{"POST", "/api/connections/plaid/start"}, {"POST", "/api/connections/plaid/complete"},
		{"POST", "/api/connections/snaptrade/start"}, {"GET", "/api/connections/mcp/webull/status"},
		{"POST", "/api/connections/mcp/webull/start"}, {"POST", "/api/bars"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			called = false
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != http.StatusUnauthorized || called || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("guest reached a private action", w.Code, called)
			}
		})
	}
	for _, tc := range []struct{ method, path string }{{"POST", "/api/price-action/evaluate"}, {"GET", "/api/price-action/structures"}} {
		called = false
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != http.StatusOK || !called {
			t.Fatal("guest public price-action route denied", tc.path, w.Code, called)
		}
	}
}

func TestPublicReadAttachesOptionalBearerUser(t *testing.T) {
	const secret = "dummy-secret"
	seen := "unset"
	h := Handler(&App{Env: map[string]string{"NODE_ENV": "production", "SUPABASE_JWT_SECRET": secret}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = UserFrom(r.Context()).ID
		w.WriteHeader(http.StatusOK)
	}))
	valid := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix()}, secret)
	expired := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(-time.Minute).Unix()}, secret)
	for _, tc := range []struct{ name, authorization, user string }{
		{"anonymous", "", ""},
		{"signed in", "Bearer " + valid, "alice"},
		{"expired", "Bearer " + expired, ""},
		{"garbage", "Bearer not-a-jwt", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen = "unset"
			r := httptest.NewRequest(http.MethodGet, "/api/quotes?symbols=ZZZ1", nil)
			if tc.authorization != "" {
				r.Header.Set("Authorization", tc.authorization)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK || seen != tc.user {
				t.Fatalf("public read status=%d user=%q, want 200 %q", w.Code, seen, tc.user)
			}
		})
	}
}

func TestPrivateAPIDefaultsClosedAndPreviewRequiresLocalTrust(t *testing.T) {
	for _, tc := range []struct {
		name, mode, preview, remote, host, origin, method string
		status                                            int
	}{
		{"missing configuration", "", "", "127.0.0.1:42", "127.0.0.1:3000", "http://127.0.0.1:5174", "POST", 503},
		{"production", "production", "true", "127.0.0.1:42", "127.0.0.1:3000", "http://127.0.0.1:5174", "POST", 503},
		{"development opt in absent", "development", "", "127.0.0.1:42", "127.0.0.1:3000", "http://127.0.0.1:5174", "POST", 503},
		{"remote client", "development", "true", "192.0.2.1:42", "127.0.0.1:3000", "http://127.0.0.1:5174", "POST", 503},
		{"proxy public host", "development", "true", "127.0.0.1:42", "desk.example", "http://127.0.0.1:5174", "POST", 503},
		{"untrusted origin", "development", "true", "127.0.0.1:42", "127.0.0.1:3000", "https://attacker.example", "POST", 503},
		{"mutation without origin", "development", "true", "127.0.0.1:42", "127.0.0.1:3000", "", "POST", 503},
		{"explicit local preview", "development", "true", "127.0.0.1:42", "127.0.0.1:3000", "http://127.0.0.1:5174", "POST", 200},
		{"same origin read", "development", "true", "127.0.0.1:42", "127.0.0.1:3000", "", "GET", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			app := &App{Env: map[string]string{"NODE_ENV": tc.mode, "ALLOW_LOCAL_PREVIEW": tc.preview}}
			h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if UserFrom(r.Context()).ID != "" {
					t.Error("preview fabricated an authenticated identity")
				}
				w.WriteHeader(200)
			}))
			r := httptest.NewRequest(tc.method, "/api/research/run", nil)
			r.Host, r.RemoteAddr = tc.host, tc.remote
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("X-Forwarded-For", "127.0.0.1")
			r.Header.Set("X-Forwarded-Host", "127.0.0.1:3000")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || called != (tc.status == 200) {
				t.Fatal("private boundary mismatch", w.Code, called)
			}
		})
	}
}

func TestJWTRequiresSubjectExpiryAndSupabaseProject(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	const project = "https://project.supabase.co"
	base := func() map[string]any {
		return map[string]any{"sub": "alice", "exp": now.Unix() + 60, "iss": project + "/auth/v1", "aud": "authenticated"}
	}
	for _, change := range []func(map[string]any){
		func(v map[string]any) { delete(v, "sub") },
		func(v map[string]any) { v["sub"] = "" },
		func(v map[string]any) { v["sub"] = []string{"alice"} },
		func(v map[string]any) { delete(v, "exp") },
		func(v map[string]any) { v["exp"] = "2000000060" },
		func(v map[string]any) { v["exp"] = now.Unix() },
		func(v map[string]any) { v["iss"] = "https://other.supabase.co/auth/v1" },
		func(v map[string]any) { delete(v, "aud") },
		func(v map[string]any) { v["aud"] = "anon" },
		func(v map[string]any) { v["aud"] = []string{"anon"} },
	} {
		claims := base()
		change(claims)
		if _, err := verifyProjectJWT(signedJWT(t, "HS256", claims, "dummy-secret"), "dummy-secret", project, now); err == nil {
			t.Fatal("invalid access claims accepted", claims)
		}
	}
	for _, aud := range []any{"authenticated", []string{"authenticated"}} {
		claims := base()
		claims["aud"] = aud
		u, err := verifyProjectJWT(signedJWT(t, "HS256", claims, "dummy-secret"), "dummy-secret", project+"/", now)
		if err != nil || u.ID != "alice" {
			t.Fatal("valid user access token rejected", u, err)
		}
	}
}

func TestURLAccessTokenIsLimitedToLiveReadStream(t *testing.T) {
	const secret = "dummy-secret"
	token := signedJWT(t, "HS256", map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix()}, secret)
	h := Handler(&App{Env: map[string]string{"SUPABASE_JWT_SECRET": secret}}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if UserFrom(r.Context()).ID != "alice" {
			t.Error("authenticated identity lost")
		}
		w.WriteHeader(200)
	}))
	for _, tc := range []struct {
		method, path, authorization string
		status                      int
	}{
		{"GET", "/api/live?token=" + token, "", 401},
		{"GET", "/api/notes?token=" + token, "", 401},
		{"POST", "/api/live?token=" + token, "", 401},
		{"GET", "/api/live?token=" + token, "Basic invalid", 401},
		{"GET", "/api/notes", "Bearer " + token, 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", tc.authorization)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("token transport boundary mismatch", tc.path, w.Code, w.Header())
		}
	}
}

func TestConfiguredAuthenticationNeverFallsBackToPreview(t *testing.T) {
	const project = "https://project.supabase.co"
	const secret = "dummy-secret"
	app := &App{Env: map[string]string{"NODE_ENV": "development", "ALLOW_LOCAL_PREVIEW": "true", "SUPABASE_JWT_SECRET": secret, "SUPABASE_URL": project}}
	h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if UserFrom(r.Context()).ID != "alice" {
			t.Error("project access token lost its owner")
		}
		w.WriteHeader(200)
	}))
	r := httptest.NewRequest("GET", "/api/notes", nil)
	r.Host, r.RemoteAddr = "127.0.0.1:3000", "127.0.0.1:50000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("configured authentication was bypassed by preview", w.Code)
	}
	claims := map[string]any{"sub": "alice", "exp": time.Now().Add(time.Minute).Unix(), "iss": project + "/auth/v1", "aud": "authenticated"}
	r = httptest.NewRequest("GET", "https://desk.example/api/notes", nil)
	r.RemoteAddr = "192.0.2.1:50000"
	r.Header.Set("Authorization", "Bearer "+signedJWT(t, "HS256", claims, secret))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("valid authenticated remote user rejected", w.Code)
	}
}
