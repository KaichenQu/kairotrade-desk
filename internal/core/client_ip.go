package core

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP keys per-client limits. Caddy (loopback, no trusted_proxies) sees the Cloudflare edge as its peer, so
// XFF's last hop is that edge and CF-Connecting-IP is the client. Remote peers cannot pick their bucket.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		if client := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); client != nil {
			return client.String()
		}
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if forwarded := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); forwarded != nil {
			return forwarded.String()
		}
	}
	if ip != nil {
		return ip.String()
	}
	return host
}
