package core

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func publicRequest(r *http.Request) bool {
	if r.Method == http.MethodOptions {
		return true
	}
	if r.Method == http.MethodPost {
		switch r.URL.Path {
		case "/api/afdian/webhook", "/api/stripe/webhook", "/api/price-action/evaluate", "/api/sentiment/ingest":
			return true
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	switch r.URL.Path {
	case "/api/config", "/api/picks", "/api/quotes", "/api/hot", "/api/watch-picks", "/api/spark", "/api/market-heatmap", "/api/bars", "/api/price-action/structures", "/api/news", "/api/news/stream", "/api/disclosures", "/api/agent-watch", "/api/calendar", "/api/cot", "/api/macro", "/api/filings", "/api/form4", "/api/analyst", "/api/data-sources", "/api/connections/mcp/callback", "/api/connections/snaptrade/callback", "/api/local-model/callback", "/api/sentiment/targets", "/api/sentiment":
		return true
	}
	return false
}

// Handler applies the same auth boundary to all domain routers, including SSE.
func Handler(app *App, api http.Handler) http.Handler {
	verifier := newAccessTokenVerifier(app)
	tickets := &streamTickets{}
	origins := map[string]bool{}
	for _, v := range strings.Split(app.Get("CORS_ORIGINS", ""), ",") {
		v = strings.TrimSpace(v)
		u, err := url.Parse(v)
		if err == nil && (u.Scheme == "https" || u.Scheme == "http" || v == "capacitor://localhost") && u.Host != "" && u.User == nil && v == u.Scheme+"://"+u.Host {
			origins[v] = true
		}
	}
	webRoot := filepath.Join(app.Root, "web", "dist")
	files := http.FileServer(http.Dir(webRoot))
	return observe(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if info, ok := r.Context().Value(requestKey{}).(*requestInfo); ok {
				info.route = r.Pattern
			}
		}()
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			if r.URL.Path == "/healthz" {
				JSON(w, 200, map[string]any{"status": "ok"})
				return
			}
			if r.URL.Path == "/readyz" {
				readiness(app, w, r)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// The hidden admin endpoint owns authentication and every method, including OPTIONS.
		if r.URL.Path == "/api/admin/redemption-codes" {
			api.ServeHTTP(w, r)
			return
		}
		// Also vary denied/no-Origin responses so shared caches cannot reuse
		// one origin's CORS decision for a different browser origin.
		w.Header().Add("Vary", "Origin")
		w.Header().Add("Vary", "Accept-Language")
		origin := r.Header.Get("Origin")
		trustedOrigin := origins[origin]
		if trustedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PATCH,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
		}
		if r.Method == http.MethodOptions {
			w.Header().Add("Vary", "Access-Control-Request-Method")
			w.Header().Add("Vary", "Access-Control-Request-Headers")
			if !trustedOrigin {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			// Public routes attach a valid Bearer user and stay anonymous when it is missing or invalid.
			if publicRequest(r) {
				parts := strings.Fields(r.Header.Get("Authorization"))
				if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
					if user, err := verifier.verify(r.Context(), parts[1]); err == nil {
						r = r.WithContext(WithUser(r.Context(), user))
					}
				}
			}
			ticketUser, ticketOK := User{}, false
			if r.Method == http.MethodGet && r.URL.Path == "/api/live" && r.URL.Query().Has("ticket") {
				ticketUser, ticketOK = tickets.consume(r.URL.Query().Get("ticket"), time.Now())
				if !ticketOK {
					JSON(w, 401, map[string]any{"error": RequestLanguage(r).Text("实时连接凭证已失效，请重新连接。", "Your live connection has expired. Please reconnect."), "code": "INVALID_STREAM_TICKET"})
					return
				}
				r = r.WithContext(WithUser(r.Context(), ticketUser))
			}
			if !publicRequest(r) && !ticketOK {
				w.Header().Set("Cache-Control", "no-store")
				if !verifier.configured() {
					if LocalPreviewRequest(app, r) {
						if r.Method == http.MethodPost && r.URL.Path == "/api/live/ticket" {
							JSON(w, 401, map[string]any{"error": RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
							return
						}
						api.ServeHTTP(w, r)
						return
					}
					Logger(app).Warn("auth_unavailable", "cause", "verifier_unconfigured")
					JSON(w, 503, map[string]any{"error": RequestLanguage(r).Text("登录暂不可用。", "Sign-in is temporarily unavailable."), "code": "AUTH_NOT_CONFIGURED"})
					return
				}
				parts := strings.Fields(r.Header.Get("Authorization"))
				token := ""
				if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
					token = parts[1]
				}
				if token == "" {
					JSON(w, 401, map[string]any{"error": RequestLanguage(r).Text("请重新登录。", "Please sign in again."), "code": "AUTH_REQUIRED"})
					return
				}
				u, err := verifier.verify(r.Context(), token)
				if err != nil {
					JSON(w, 401, map[string]any{"error": RequestLanguage(r).Text("登录已失效，请重新登录。", "Your session has expired. Please sign in again."), "code": "AUTH_REQUIRED"})
					return
				}
				r = r.WithContext(WithUser(r.Context(), u))
			}
			if r.Method == http.MethodPost && r.URL.Path == "/api/live/ticket" {
				token, ok := tickets.issue(UserFrom(r.Context()), time.Now())
				if !ok {
					JSON(w, 429, map[string]any{"error": RequestLanguage(r).Text("请稍后重新连接。", "Please wait a moment before reconnecting."), "code": "STREAM_TICKET_LIMIT"})
					return
				}
				JSON(w, 200, map[string]any{"ticket": token, "expires_in": 30})
				return
			}
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if strings.HasPrefix(segment, ".") {
				http.NotFound(w, r)
				return
			}
		}
		path := filepath.Join(webRoot, filepath.FromSlash(r.URL.Path))
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(webRoot, "index.html"))
	}))
}
