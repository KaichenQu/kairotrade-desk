package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func sha(v string) string { b := sha256.Sum256([]byte(v)); return hex.EncodeToString(b[:]) }
func mac(key []byte, v string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(v))
	return m.Sum(nil)
}
func (s *Service) r2Enabled() bool {
	return s.app.Get("R2_ACCOUNT_ID", "") != "" && s.app.Get("R2_ACCESS_KEY_ID", "") != "" && s.app.Get("R2_SECRET_ACCESS_KEY", "") != "" && s.app.Get("R2_BUCKET", "trade-notes") != ""
}
func encodeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(url.QueryEscape(p), "+", "%20")
	}
	return strings.Join(parts, "/")
}

type r2Body struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b r2Body) Close() error { b.cancel(); return b.ReadCloser.Close() }

func (s *Service) r2Fetch(ctx context.Context, method, key, q, body string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	host := s.app.Get("R2_ACCOUNT_ID", "") + ".r2.cloudflarestorage.com"
	path := "/" + s.app.Get("R2_BUCKET", "trade-notes")
	if key != "" {
		path += "/" + encodeKey(key)
	}
	now := s.now().UTC().Format("20060102T150405Z")
	date := now[:8]
	payload := sha(body)
	canonicalHeaders := "host:" + host + "\nx-amz-content-sha256:" + payload + "\nx-amz-date:" + now + "\n"
	signed := "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{method, path, q, canonicalHeaders, signed, payload}, "\n")
	scope := date + "/auto/s3/aws4_request"
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", now, scope, sha(canonical)}, "\n")
	signing := mac(mac(mac(mac([]byte("AWS4"+s.app.Get("R2_SECRET_ACCESS_KEY", "")), date), "auto"), "s3"), "aws4_request")
	sig := hex.EncodeToString(mac(signing, toSign))
	target := "https://" + host + path
	if q != "" {
		target += "?" + q
	}
	r, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		cancel()
		return nil, e
	}
	r.Header.Set("x-amz-content-sha256", payload)
	r.Header.Set("x-amz-date", now)
	r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.app.Get("R2_ACCESS_KEY_ID", "")+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
	client := *s.app.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(r)
	if err != nil {
		cancel()
		return nil, err
	}
	response.Body = r2Body{response.Body, cancel}
	return response, nil
}
func (s *Service) r2Put(ctx context.Context, key, body string) error {
	r, e := s.r2Fetch(ctx, "PUT", key, "", body)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode >= 300 {
		return fmt.Errorf("R2 PUT: %d", r.StatusCode)
	}
	return nil
}
func (s *Service) r2Get(ctx context.Context, key string) (string, bool, error) {
	r, e := s.r2Fetch(ctx, "GET", key, "", "")
	if e != nil {
		return "", false, e
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return "", false, nil
	}
	if r.StatusCode >= 300 {
		return "", false, fmt.Errorf("R2 GET: %d", r.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	return string(b), true, e
}
func (s *Service) r2Delete(ctx context.Context, key string) error {
	r, e := s.r2Fetch(ctx, "DELETE", key, "", "")
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode >= 300 && r.StatusCode != 404 {
		return fmt.Errorf("R2 DELETE: %d", r.StatusCode)
	}
	return nil
}
func (s *Service) r2List(ctx context.Context, prefix string) ([]string, error) {
	keys := []string{}
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		r, e := s.r2Fetch(ctx, "GET", "", strings.ReplaceAll(q.Encode(), "+", "%20"), "")
		if e != nil {
			return nil, e
		}
		if r.StatusCode >= 300 {
			r.Body.Close()
			return nil, fmt.Errorf("R2 LIST: %d", r.StatusCode)
		}
		var result struct {
			Contents []struct {
				Key string `xml:"Key"`
			} `xml:"Contents"`
			Next string `xml:"NextContinuationToken"`
		}
		e = xml.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&result)
		r.Body.Close()
		if e != nil {
			return nil, e
		}
		for _, item := range result.Contents {
			keys = append(keys, item.Key)
		}
		token = result.Next
		if token == "" {
			break
		}
	}
	return keys, nil
}
