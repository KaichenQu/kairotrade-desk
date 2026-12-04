package core

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

type accessToken struct {
	alg, kid string
	claims   map[string]any
	signed   string
	sig      []byte
}

func parseAccessToken(token string) (accessToken, error) {
	if len(token) > 16384 {
		return accessToken{}, errors.New("access token too large")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return accessToken{}, errors.New("invalid access token")
	}
	header, e1 := base64.RawURLEncoding.DecodeString(parts[0])
	payload, e2 := base64.RawURLEncoding.DecodeString(parts[1])
	signature, e3 := base64.RawURLEncoding.DecodeString(parts[2])
	var h, claims map[string]any
	if e1 != nil || e2 != nil || e3 != nil || len(signature) == 0 || json.Unmarshal(header, &h) != nil || json.Unmarshal(payload, &claims) != nil {
		return accessToken{}, errors.New("invalid access token")
	}
	for _, field := range []string{"jku", "x5u", "jwk", "x5c", "crit"} {
		if _, present := h[field]; present {
			return accessToken{}, errors.New("unsupported access token header")
		}
	}
	if typ, present := h["typ"]; present && typ != "JWT" {
		return accessToken{}, errors.New("unsupported access token type")
	}
	alg, kid := String(h["alg"]), String(h["kid"])
	if alg != "HS256" && alg != "ES256" && alg != "RS256" {
		return accessToken{}, errors.New("unsupported access token algorithm")
	}
	if alg != "HS256" && (kid == "" || len(kid) > 256 || strings.ContainsAny(kid, "\x00\r\n")) {
		return accessToken{}, errors.New("missing signing key identifier")
	}
	return accessToken{alg, kid, claims, parts[0] + "." + parts[1], signature}, nil
}

func accessClaims(claims map[string]any, project string, now time.Time) (User, error) {
	sub, ok := claims["sub"].(string)
	if !ok || sub == "" || strings.TrimSpace(sub) != sub {
		return User{}, errors.New("missing subject")
	}
	exp, ok := claims["exp"].(float64)
	if !ok || float64(now.Unix()) >= exp {
		return User{}, errors.New("invalid or expired token")
	}
	if value, present := claims["nbf"]; present {
		nbf, ok := value.(float64)
		if !ok || float64(now.Unix()) < nbf {
			return User{}, errors.New("inactive token")
		}
	}
	if project != "" {
		if claims["iss"] != project+"/auth/v1" {
			return User{}, errors.New("invalid issuer")
		}
		validAudience := claims["aud"] == "authenticated"
		if values, ok := claims["aud"].([]any); ok {
			for _, value := range values {
				if value == "authenticated" {
					validAudience = true
				}
			}
		}
		if !validAudience {
			return User{}, errors.New("invalid audience")
		}
	}
	return User{ID: sub, Email: String(claims["email"])}, nil
}

func verifyJWT(token, secret string, now time.Time) (User, error) {
	return verifyProjectJWT(token, secret, "", now)
}

func verifyProjectJWT(token, secret, project string, now time.Time) (User, error) {
	parsed, err := parseAccessToken(token)
	if err != nil {
		return User{}, err
	}
	if parsed.alg != "HS256" || secret == "" {
		return User{}, errors.New("HS256 authentication is not configured")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parsed.signed))
	if !hmac.Equal(parsed.sig, mac.Sum(nil)) {
		return User{}, errors.New("invalid signature")
	}
	return accessClaims(parsed.claims, strings.TrimRight(project, "/"), now)
}

type jwtPublicKey struct {
	alg string
	key any
}

type accessTokenVerifier struct {
	app             *App
	project, secret string
	valid           bool
	now             func() time.Time
	mu              sync.Mutex
	keys            map[string]jwtPublicKey
	expires, retry  time.Time
	inflight        chan struct{}
}

func newAccessTokenVerifier(app *App) *accessTokenVerifier {
	project, err := SupabaseProjectURL(app)
	secret := app.Get("SUPABASE_JWT_SECRET", "")
	valid := err == nil || (app.Get("SUPABASE_URL", "") == "" && secret != "")
	return &accessTokenVerifier{app: app, project: project, secret: secret, valid: valid, now: time.Now}
}

func (v *accessTokenVerifier) configured() bool {
	return v.valid && (v.project != "" || v.secret != "")
}

func (v *accessTokenVerifier) verify(ctx context.Context, raw string) (User, error) {
	parsed, err := parseAccessToken(raw)
	if err != nil || !v.configured() {
		return User{}, errors.New("invalid authentication")
	}
	user, err := accessClaims(parsed.claims, v.project, v.now())
	if err != nil {
		return User{}, err
	}
	if parsed.alg == "HS256" {
		return verifyProjectJWT(raw, v.secret, v.project, v.now())
	}
	if v.project == "" {
		return User{}, errors.New("asymmetric authentication requires a project")
	}
	key, err := v.signingKey(ctx, parsed.kid, parsed.alg)
	if err != nil {
		return User{}, err
	}
	hash := sha256.Sum256([]byte(parsed.signed))
	switch public := key.key.(type) {
	case *ecdsa.PublicKey:
		if parsed.alg != "ES256" || len(parsed.sig) != 64 || !ecdsa.Verify(public, hash[:], new(big.Int).SetBytes(parsed.sig[:32]), new(big.Int).SetBytes(parsed.sig[32:])) {
			return User{}, errors.New("invalid ES256 signature")
		}
	case *rsa.PublicKey:
		if parsed.alg != "RS256" || rsa.VerifyPKCS1v15(public, crypto.SHA256, hash[:], parsed.sig) != nil {
			return User{}, errors.New("invalid RS256 signature")
		}
	default:
		return User{}, errors.New("unsupported signing key")
	}
	return user, nil
}

func (v *accessTokenVerifier) signingKey(ctx context.Context, kid, alg string) (jwtPublicKey, error) {
	for {
		v.mu.Lock()
		now := v.now()
		if key, ok := v.keys[kid]; ok && key.alg == alg && now.Before(v.expires) {
			v.mu.Unlock()
			return key, nil
		}
		if pending := v.inflight; pending != nil {
			v.mu.Unlock()
			select {
			case <-pending:
				continue
			case <-ctx.Done():
				return jwtPublicKey{}, ctx.Err()
			}
		}
		if now.Before(v.retry) {
			v.mu.Unlock()
			return jwtPublicKey{}, errors.New("signing key unavailable")
		}
		v.inflight = make(chan struct{})
		v.retry = now.Add(30 * time.Second)
		v.mu.Unlock()
		keys, err := v.fetchKeys(ctx)
		v.mu.Lock()
		if err == nil {
			v.keys, v.expires = keys, v.now().Add(5*time.Minute)
		}
		close(v.inflight)
		v.inflight = nil
		key, ok := keys[kid]
		v.mu.Unlock()
		if err != nil {
			return jwtPublicKey{}, err
		}
		if !ok || key.alg != alg {
			return jwtPublicKey{}, errors.New("unknown signing key")
		}
		return key, nil
	}
}

func (v *accessTokenVerifier) fetchKeys(ctx context.Context) (map[string]jwtPublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", v.project+"/auth/v1/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	base := v.app.Client
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("signing key discovery unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("signing key discovery unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return nil, errors.New("invalid signing key response")
	}
	var document struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if json.Unmarshal(data, &document) != nil || len(document.Keys) == 0 || len(document.Keys) > 16 {
		return nil, errors.New("invalid signing key set")
	}
	keys := map[string]jwtPublicKey{}
	for _, raw := range document.Keys {
		kid, key, err := parseSigningKey(raw)
		if err != nil {
			return nil, err
		}
		if _, duplicate := keys[kid]; duplicate {
			return nil, errors.New("ambiguous signing key identifier")
		}
		keys[kid] = key
	}
	return keys, nil
}

func parseSigningKey(raw json.RawMessage) (string, jwtPublicKey, error) {
	var key struct {
		Kid, Alg, Kty, Crv, X, Y, N, E, Use, D string
		KeyOps                                 []string `json:"key_ops"`
	}
	invalid := errors.New("unsupported public signing key")
	if json.Unmarshal(raw, &key) != nil || key.Kid == "" || len(key.Kid) > 256 || key.D != "" || (key.Use != "" && key.Use != "sig") {
		return "", jwtPublicKey{}, invalid
	}
	if len(key.KeyOps) > 0 && (len(key.KeyOps) != 1 || key.KeyOps[0] != "verify") {
		return "", jwtPublicKey{}, invalid
	}
	decode := base64.RawURLEncoding.DecodeString
	if key.Alg == "ES256" && key.Kty == "EC" && key.Crv == "P-256" {
		x, e1 := decode(key.X)
		y, e2 := decode(key.Y)
		if e1 == nil && e2 == nil && len(x) == 32 && len(y) == 32 {
			public := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
			if public.Curve.IsOnCurve(public.X, public.Y) {
				return key.Kid, jwtPublicKey{key.Alg, public}, nil
			}
		}
	}
	if key.Alg == "RS256" && key.Kty == "RSA" {
		n, e1 := decode(key.N)
		e, e2 := decode(key.E)
		if e1 == nil && e2 == nil && len(n) >= 256 && len(n) <= 512 && len(e) > 0 && len(e) <= 4 {
			modulus, exponent := new(big.Int).SetBytes(n), new(big.Int).SetBytes(e).Int64()
			if modulus.BitLen() >= 2048 && modulus.BitLen() <= 4096 && exponent >= 3 && exponent <= 1<<31-1 && exponent%2 == 1 {
				return key.Kid, jwtPublicKey{key.Alg, &rsa.PublicKey{N: modulus, E: int(exponent)}}, nil
			}
		}
	}
	return "", jwtPublicKey{}, invalid
}
