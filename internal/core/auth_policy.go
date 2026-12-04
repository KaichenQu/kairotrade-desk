package core

import (
	"net"
	"net/http"
	"net/url"
)

func previewLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func previewOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || !previewLoopback(u.Hostname()) {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// LocalPreviewRequest is an explicit development exception, never a fallback
// for a shared server missing authentication. Forwarded headers are not trusted.
func LocalPreviewRequest(app *App, r *http.Request) bool {
	if app.Get("NODE_ENV", "") != "development" || app.Get("ALLOW_LOCAL_PREVIEW", "") != "true" {
		return false
	}
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !previewLoopback(remote) {
		return false
	}
	hostURL, err := url.Parse("http://" + r.Host)
	if err != nil || hostURL.User != nil || !previewLoopback(hostURL.Hostname()) {
		return false
	}
	appOrigin := previewOrigin(app.Get("PUBLIC_APP_URL", "http://127.0.0.1:5174"))
	apiOrigin := previewOrigin(app.Get("PUBLIC_API_URL", "http://127.0.0.1:3000"))
	if appOrigin == "" || apiOrigin == "" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		return origin == appOrigin || origin == apiOrigin
	}
	// Same-origin GETs need not carry Origin. Mutations must carry the exact
	// trusted development origin even when the request comes from loopback.
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Sec-Fetch-Site") != "cross-site"
}
