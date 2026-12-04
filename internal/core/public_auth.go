package core

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var publishableKeyPattern = regexp.MustCompile(`^sb_publishable_[A-Za-z0-9_-]+$`)

// SupabaseProjectURL is the single trusted origin for public client bootstrap,
// access-token issuer checks and JWKS discovery. Tokens never select this URL.
func SupabaseProjectURL(app *App) (string, error) {
	raw := strings.TrimSpace(app.Get("SUPABASE_URL", ""))
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || (u.Path != "" && u.Path != "/") {
		return "", errors.New("invalid Supabase project URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && app.Get("NODE_ENV", "") == "development" && previewLoopback(u.Hostname())) {
		return "", errors.New("Supabase project requires HTTPS")
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" {
		host = strings.TrimSuffix(host, ":443")
	} else if u.Scheme == "http" && u.Port() == "80" {
		host = strings.TrimSuffix(host, ":80")
	}
	return u.Scheme + "://" + host, nil
}

func isPublicSupabaseKey(key string) bool {
	if key == "" || len(key) > 8192 {
		return false
	}
	if publishableKeyPattern.MatchString(key) {
		return true
	}
	parts := strings.Split(key, ".")
	if len(parts) != 3 {
		return false
	}
	header, e1 := base64.RawURLEncoding.DecodeString(parts[0])
	payload, e2 := base64.RawURLEncoding.DecodeString(parts[1])
	signature, e3 := base64.RawURLEncoding.DecodeString(parts[2])
	var h, claims map[string]any
	return e1 == nil && e2 == nil && e3 == nil && len(signature) > 0 && json.Unmarshal(header, &h) == nil && json.Unmarshal(payload, &claims) == nil && h["alg"] == "HS256" && claims["role"] == "anon"
}

// PublicAuthConfig exposes an explicit allowlist of public values. In
// particular, a service-role credential is never a fallback client API key.
func PublicAuthConfig(app *App) map[string]any {
	providers := map[string]any{"google": false, "apple": false, "email": false}
	out := map[string]any{"configured": false, "url": nil, "publishableKey": nil, "providers": providers}
	rawURL := strings.TrimSpace(app.Get("SUPABASE_URL", ""))
	key := strings.TrimSpace(app.Get("SUPABASE_PUBLISHABLE_KEY", app.Get("SUPABASE_ANON_KEY", "")))
	project, err := SupabaseProjectURL(app)
	if (rawURL != "" && err != nil) || (key != "" && !isPublicSupabaseKey(key)) {
		out["reason"] = "invalid_public_configuration"
		return out
	}
	if rawURL == "" || key == "" {
		out["reason"] = "missing_configuration"
		return out
	}
	out["configured"], out["url"], out["publishableKey"] = true, project, key
	providers["google"] = app.Get("AUTH_GOOGLE_ENABLED", "true") == "true"
	providers["apple"] = app.Get("AUTH_APPLE_ENABLED", "false") == "true"
	providers["email"] = app.Get("AUTH_EMAIL_ENABLED", "true") == "true"
	return out
}
