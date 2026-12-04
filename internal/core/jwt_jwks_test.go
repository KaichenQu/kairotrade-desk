package core

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type jwksTransport func(*http.Request) (*http.Response, error)

func (f jwksTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jwksResponse(keys ...map[string]any) *http.Response {
	data, _ := json.Marshal(map[string]any{"keys": keys})
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(data)))}
}

func ecSigningFixture(t *testing.T, kid string) (*ecdsa.PrivateKey, map[string]any) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return private, map[string]any{"kid": kid, "alg": "ES256", "kty": "EC", "crv": "P-256", "use": "sig", "key_ops": []string{"verify"}, "x": base64.RawURLEncoding.EncodeToString(private.X.FillBytes(make([]byte, 32))), "y": base64.RawURLEncoding.EncodeToString(private.Y.FillBytes(make([]byte, 32)))}
}

func publicSignedJWT(t *testing.T, private any, alg, kid string, claims, extra map[string]any) string {
	t.Helper()
	header := map[string]any{"alg": alg, "kid": kid, "typ": "JWT"}
	for key, value := range extra {
		header[key] = value
	}
	h, _ := json.Marshal(header)
	p, _ := json.Marshal(claims)
	message := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	hash := sha256.Sum256([]byte(message))
	var signature []byte
	switch key := private.(type) {
	case *ecdsa.PrivateKey:
		r, s, err := ecdsa.Sign(rand.Reader, key, hash[:])
		if err != nil {
			t.Fatal(err)
		}
		signature = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case *rsa.PrivateKey:
		var err error
		signature, err = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown signing fixture")
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func jwtTestClaims(project string, now time.Time) map[string]any {
	return map[string]any{"sub": "alice", "email": "alice@example.com", "iss": project + "/auth/v1", "aud": "authenticated", "exp": now.Add(time.Hour).Unix()}
}

func TestJWKSAuthenticatesES256AndRS256WithoutLegacySecret(t *testing.T) {
	const project = "https://project.supabase.co"
	now := time.Now()
	ec, ecJWK := ecSigningFixture(t, "ec-key")
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaJWK := map[string]any{"kid": "rsa-key", "alg": "RS256", "kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(rsaKey.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.E)).Bytes())}
	for _, fixture := range []struct {
		private  any
		alg, kid string
	}{{ec, "ES256", "ec-key"}, {rsaKey, "RS256", "rsa-key"}} {
		calls := 0
		app := &App{Env: map[string]string{"SUPABASE_URL": project}, Client: &http.Client{Transport: jwksTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			deadline, bounded := r.Context().Deadline()
			if r.URL.String() != project+"/auth/v1/.well-known/jwks.json" || r.Method != "GET" || r.Header.Get("Authorization") != "" || !bounded || time.Until(deadline) > 5*time.Second {
				t.Error("JWKS request escaped its pinned, unauthenticated boundary")
			}
			return jwksResponse(ecJWK, rsaJWK), nil
		})}}
		h := Handler(app, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if UserFrom(r.Context()).ID != "alice" {
				t.Error("OAuth user identity lost")
			}
			w.WriteHeader(200)
		}))
		for i := 0; i < 2; i++ {
			r := httptest.NewRequest("GET", "/api/notes", nil)
			r.Header.Set("Authorization", "Bearer "+publicSignedJWT(t, fixture.private, fixture.alg, fixture.kid, jwtTestClaims(project, now), nil))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatal("modern OAuth access token rejected", fixture.alg, w.Code)
			}
		}
		if calls != 1 {
			t.Fatal("valid key was not reused", calls)
		}
	}
}

func TestJWTRejectsInvalidClaimsAndHeaderURLsBeforeDiscovery(t *testing.T) {
	const project = "https://project.supabase.co"
	now := time.Now()
	private, _ := ecSigningFixture(t, "key")
	v := newAccessTokenVerifier(&App{Env: map[string]string{"SUPABASE_URL": project}, Client: &http.Client{Transport: jwksTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("untrusted token triggered discovery")
		return nil, nil
	})}})
	for _, change := range []func(map[string]any){
		func(v map[string]any) { v["iss"] = "https://attacker.example/auth/v1" },
		func(v map[string]any) { v["aud"] = "anon" },
		func(v map[string]any) { delete(v, "sub") },
		func(v map[string]any) { delete(v, "exp") },
		func(v map[string]any) { v["exp"] = now.Add(-time.Second).Unix() },
	} {
		claims := jwtTestClaims(project, now)
		change(claims)
		if _, err := v.verify(context.Background(), publicSignedJWT(t, private, "ES256", "key", claims, nil)); err == nil {
			t.Fatal("invalid claims accepted")
		}
	}
	for _, extra := range []map[string]any{{"jku": "https://attacker.example/keys"}, {"x5u": "http://127.0.0.1/private"}, {"jwk": map[string]any{}}, {"crit": []string{}}, {"alg": "none"}, {"kid": ""}} {
		if _, err := v.verify(context.Background(), publicSignedJWT(t, private, "ES256", "key", jwtTestClaims(project, now), extra)); err == nil {
			t.Fatal("unsupported header accepted", extra)
		}
	}
	if _, err := v.verify(context.Background(), strings.Repeat("a", 16385)); err == nil {
		t.Fatal("oversized token accepted")
	}
}

func TestJWKSCooldownRotationExpiryAndNoStaleAuthentication(t *testing.T) {
	const project = "https://project.supabase.co"
	now := time.Now()
	first, firstJWK := ecSigningFixture(t, "first")
	second, secondJWK := ecSigningFixture(t, "second")
	keys := []map[string]any{firstJWK}
	calls, unavailable := 0, false
	v := newAccessTokenVerifier(&App{Env: map[string]string{"SUPABASE_URL": project}, Client: &http.Client{Transport: jwksTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if unavailable {
			return nil, errors.New("offline fixture")
		}
		return jwksResponse(keys...), nil
	})}})
	v.now = func() time.Time { return now }
	firstToken := publicSignedJWT(t, first, "ES256", "first", jwtTestClaims(project, now), nil)
	secondToken := publicSignedJWT(t, second, "ES256", "second", jwtTestClaims(project, now), nil)
	if _, err := v.verify(context.Background(), firstToken); err != nil {
		t.Fatal(err)
	}
	keys = []map[string]any{firstJWK, secondJWK}
	if _, err := v.verify(context.Background(), secondToken); err == nil || calls != 1 {
		t.Fatal("unknown kid bypassed refresh cooldown", err, calls)
	}
	now = now.Add(31 * time.Second)
	if _, err := v.verify(context.Background(), secondToken); err != nil || calls != 2 {
		t.Fatal("rotated key not discovered", err, calls)
	}
	keys = []map[string]any{secondJWK}
	now = now.Add(5*time.Minute + time.Second)
	if _, err := v.verify(context.Background(), firstToken); err == nil || calls != 3 {
		t.Fatal("revoked key remained trusted after cache expiry", err, calls)
	}
	unavailable = true
	now = now.Add(5*time.Minute + time.Second)
	for i := 0; i < 2; i++ {
		if _, err := v.verify(context.Background(), secondToken); err == nil {
			t.Fatal("expired cached key authenticated during discovery failure")
		}
	}
	if calls != 4 {
		t.Fatal("discovery failure did not back off", calls)
	}
}

func TestJWKSSingleFlightWaiterCancellation(t *testing.T) {
	const project = "https://project.supabase.co"
	private, key := ecSigningFixture(t, "key")
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	var calls atomic.Int32
	v := newAccessTokenVerifier(&App{Env: map[string]string{"SUPABASE_URL": project}, Client: &http.Client{Transport: jwksTransport(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return jwksResponse(key), nil
	})}})
	token := publicSignedJWT(t, private, "ES256", "key", jwtTestClaims(project, time.Now()), nil)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := v.verify(context.Background(), token); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("fixture discovery did not start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.verify(ctx, token); !errors.Is(err, context.Canceled) {
		t.Fatal("waiting request did not honor cancellation", err)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := v.verify(context.Background(), token); err != nil {
				t.Error(err)
			}
		}()
	}
	unblock()
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent discovery duplicated", calls.Load())
	}
}

func TestJWKSRejectsRedirectsOversizedAndAmbiguousKeys(t *testing.T) {
	const project = "https://project.supabase.co"
	private, key := ecSigningFixture(t, "key")
	token := publicSignedJWT(t, private, "ES256", "key", jwtTestClaims(project, time.Now()), nil)
	for _, makeResponse := range []func() *http.Response{
		func() *http.Response {
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"http://127.0.0.1/private"}}, Body: io.NopCloser(strings.NewReader("redirect"))}
		},
		func() *http.Response {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", (64<<10)+1)))}
		},
		func() *http.Response { return jwksResponse(key, key) },
		func() *http.Response {
			keys := make([]map[string]any, 17)
			for i := range keys {
				keys[i] = key
			}
			return jwksResponse(keys...)
		},
		func() *http.Response {
			return jwksResponse(map[string]any{"kid": "key", "alg": "HS256", "kty": "oct", "k": "not-a-public-key"})
		},
	} {
		calls := 0
		v := newAccessTokenVerifier(&App{Env: map[string]string{"SUPABASE_URL": project, "SUPABASE_JWT_SECRET": "legacy-secret"}, Client: &http.Client{Transport: jwksTransport(func(*http.Request) (*http.Response, error) { calls++; return makeResponse(), nil })}})
		if _, err := v.verify(context.Background(), token); err == nil || calls != 1 {
			t.Fatal("unsafe JWKS accepted or legacy fallback attempted", err, calls)
		}
	}
}

func TestJWKSCacheCannotBeBorrowedAcrossProjectOrAlgorithm(t *testing.T) {
	private, key := ecSigningFixture(t, "shared-kid")
	otherPrivate, otherKey := ecSigningFixture(t, "shared-kid")
	for _, fixture := range []struct {
		project  string
		key      map[string]any
		signer   *ecdsa.PrivateKey
		accepted bool
	}{
		{"https://first.supabase.co", key, private, true},
		{"https://second.supabase.co", otherKey, private, false},
		{"https://third.supabase.co", key, otherPrivate, false},
	} {
		v := newAccessTokenVerifier(&App{Env: map[string]string{"SUPABASE_URL": fixture.project}, Client: &http.Client{Transport: jwksTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != fixture.project+"/auth/v1/.well-known/jwks.json" {
				t.Error("project discovery changed")
			}
			return jwksResponse(fixture.key), nil
		})}})
		_, err := v.verify(context.Background(), publicSignedJWT(t, fixture.signer, "ES256", "shared-kid", jwtTestClaims(fixture.project, time.Now()), nil))
		if (err == nil) != fixture.accepted {
			t.Fatal("project or signature isolation failed", fixture.project, err)
		}
	}
	encoded, _ := json.Marshal(map[string]any{"kid": "key", "alg": "RS256", "kty": "EC", "crv": "P-256", "x": key["x"], "y": key["y"]})
	if _, _, err := parseSigningKey(encoded); err == nil {
		t.Fatal("algorithm and key type mismatch accepted")
	}
}
