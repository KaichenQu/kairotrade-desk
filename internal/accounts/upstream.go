package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"kairotrade/internal/core"
)

const (
	upstreamBodyLimit        = 4 << 20
	aggregatorRequestTimeout = 15 * time.Second
)

// upstreamDo sends one request with the shared client, but hands redirects
// back as responses so an upstream cannot bounce credentials to another host.
func (s *Service) upstreamDo(ctx context.Context, method, target string, headers map[string]string, body io.Reader) (*http.Response, error) {
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return client.Do(r)
}

func decodeLimited(r io.Reader, out any) error {
	d := json.NewDecoder(io.LimitReader(r, upstreamBodyLimit))
	d.UseNumber()
	return d.Decode(out)
}

// providerRequest is the aggregator (SnapTrade, Plaid) call: bounded, no
// redirects, non-2xx is an error, and an empty body decodes to nothing.
func (s *Service) providerRequest(ctx context.Context, method, target string, headers map[string]string, body io.Reader, out any) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, aggregatorRequestTimeout)
	defer cancel()
	res, e := s.upstreamDo(ctx, method, target, headers, body)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res, errors.New("provider request failed")
	}
	if out != nil && res.StatusCode != 204 {
		e = decodeLimited(res.Body, out)
		if errors.Is(e, io.EOF) {
			e = nil
		}
	}
	return res, e
}

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// authorizationURL adds the OAuth request parameters to a provider-published
// authorization endpoint, keeping any query the provider put there.
func authorizationURL(endpoint string, params map[string]string) *url.URL {
	u, _ := url.Parse(endpoint)
	q := u.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u
}

// connectionsRedirect returns the browser to the workspace. The callback URL
// carried a code and state, so it must not be cached or sent as a Referer.
func (s *Service) connectionsRedirect(w http.ResponseWriter, r *http.Request, rawQuery string) {
	st := s.settings()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !st.valid {
		http.Error(w, core.RequestLanguage(r).Text("连接服务尚未配置。", "Connection service is not configured."), 503)
		return
	}
	http.Redirect(w, r, origin(st.app)+"/connections?"+rawQuery, 303)
}

// authorizationOnly marks a status payload as carrying no account data.
func authorizationOnly(out map[string]any) map[string]any {
	out["dataConsumed"] = false
	out["dataUsage"] = "authorization_only"
	return out
}

func readConnectionBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	b, e := core.ReadJSON(r)
	if e != nil {
		fail(w, 400, core.RequestLanguage(r).Text("请求格式无效。", "Invalid JSON body"))
		return nil, false
	}
	return b, true
}

func has(v any, want string) bool {
	for _, x := range core.Array(v) {
		if x == want {
			return true
		}
	}
	return false
}

func stringArray(v any) []string {
	out := []string{}
	for _, x := range core.Array(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
