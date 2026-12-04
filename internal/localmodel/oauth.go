package localmodel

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
	"fmt"
	"io"
	"kairotrade/internal/core"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func randomURL(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Service) connect(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, true) {
		core.JSON(w, 403, map[string]any{"error": core.RequestLanguage(r).Text("本机订阅暂不可用。", "The local subscription is temporarily unavailable."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	owner := s.owner(r)
	if owner == "" {
		core.JSON(w, 401, map[string]any{"error": core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for state, attempt := range s.pending {
		if time.Now().After(attempt.ExpiresAt) || attempt.Owner == owner {
			delete(s.pending, state)
		}
	}

	s.epoch[owner]++
	for id, result := range s.signIns {
		if time.Now().After(result.ExpiresAt) || id == owner {
			delete(s.signIns, id)
		}
	}
	if len(s.signIns) >= 16 {
		core.JSON(w, 429, map[string]any{"error": core.RequestLanguage(r).Text("登录尝试过多，请稍后重试。", "Too many sign-in attempts. Please try again later."), "code": "SIGN_IN_RATE_LIMITED"})
		return
	}
	if len(s.pending) >= 16 {
		core.JSON(w, 429, map[string]any{"error": core.RequestLanguage(r).Text("登录尝试过多，请稍后重试。", "Too many sign-in attempts. Please try again later."), "code": "SIGN_IN_RATE_LIMITED"})
		return
	}
	hostID, err := s.hostID()
	if err != nil {
		core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("本机连接暂不可用，请稍后重试。", "The local connection is temporarily unavailable. Please try again later."), "code": "LOCAL_STORAGE_UNAVAILABLE"})
		return
	}
	var proofs [3]string
	for i, size := range []int{32, 32, 48} {
		proofs[i], err = randomURL(size)
		if err != nil {
			core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("暂时无法发起登录，请稍后重试。", "Could not start sign-in. Please try again later."), "code": "SIGN_IN_UNAVAILABLE"})
			return
		}
	}
	state, nonce, verifier := proofs[0], proofs[1], proofs[2]
	cred, _ := s.read(owner)
	clientID := "dynamic_agent_client"
	subject := ""
	if cred != nil {
		clientID, subject = cred.ClientID, cred.Subject
	} else if registered, err := s.readRegistration(owner); err == nil {
		clientID = registered
	} else if !errors.Is(err, os.ErrNotExist) {
		core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("本机连接暂不可用，请稍后重试。", "The local connection is temporarily unavailable. Please try again later."), "code": "LOCAL_STORAGE_UNAVAILABLE"})
		return
	}
	redirect := "http://" + r.Host + "/api/local-model/callback"
	s.pending[state] = pending{Language: core.RequestLanguage(r), Owner: owner, Epoch: s.epoch[owner], State: state, Nonce: nonce, Verifier: verifier, RedirectURI: redirect, ClientID: clientID, Subject: subject, ExpiresAt: time.Now().Add(10 * time.Minute)}
	s.signIns[owner] = signInResult{Status: "pending", ExpiresAt: time.Now().Add(10 * time.Minute)}
	q := url.Values{"client_id": {clientID}, "response_type": {"code"}, "redirect_uri": {redirect}, "scope": {scope}, "resource": {resource}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "ext_agent_host_id": {hostID}}
	h := sha256.Sum256([]byte(verifier))
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(h[:]))
	if clientID == "dynamic_agent_client" {
		q.Set("agent_name_hint", "KairoTrade")
	}
	w.Header().Set("Cache-Control", "no-store")
	core.JSON(w, 200, map[string]any{"authorizationUrl": s.authorizeURL + "?" + q.Encode()})
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, false) {
		http.Error(w, core.RequestLanguage(r).Text("本机登录未启用。", "Local sign-in is disabled."), 403)
		return
	}
	state := r.URL.Query().Get("state")
	s.mu.Lock()
	p, exists := s.pending[state]
	delete(s.pending, state)
	s.mu.Unlock()
	if !exists || state == "" || time.Now().After(p.ExpiresAt) || p.RedirectURI != "http://"+r.Host+r.URL.Path {
		http.Error(w, core.RequestLanguage(r).Text("本次登录已失效，请重新发起。", "Sign-in attempt expired or invalid."), 400)
		return
	}
	if r.URL.Query().Get("error") != "" {
		s.failSignIn(w, p, "authorization:"+safeOAuthCode(r.URL.Query().Get("error")), oauthFailure(r.URL.Query().Get("error")))
		return
	}
	code := r.URL.Query().Get("code")
	clientID := p.ClientID
	if p.ClientID == "dynamic_agent_client" {
		clientID = r.URL.Query().Get("client_id")
	} else if got := r.URL.Query().Get("client_id"); got != "" && got != clientID {
		s.failSignIn(w, p, "client_mismatch", core.Copy("登录返回的应用身份不匹配，请重新授权。", "The application identity did not match. Please reconnect."))
		return
	}
	if code == "" || !validClientID(clientID) {
		s.failSignIn(w, p, "incomplete_callback", core.Copy("授权回调缺少必要信息，请重新发起登录。", "The sign-in response was incomplete. Please start again."))
		return
	}
	// Save registration before exchange so invalid_grant never forces registration
	// again. A registration is not an authenticated identity or a usable grant.
	if p.ClientID == "dynamic_agent_client" {
		s.mu.Lock()
		current := s.epoch[p.Owner] == p.Epoch
		var err error
		if current {
			err = s.writeRegistration(p.Owner, clientID)
		}
		s.mu.Unlock()
		if !current {
			callbackPage(w, p.Language, false, p.Language.Text("本次登录已取消，或已由新登录取代。", "This sign-in was canceled or replaced by a new attempt."))
			return
		}
		if err != nil {
			s.failSignIn(w, p, "registration_storage", core.Copy("无法安全保存应用注册，请检查配置目录权限和磁盘空间。", "Could not save the app registration. Check folder permissions and disk space."))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code}, "code_verifier": {p.Verifier}, "redirect_uri": {p.RedirectURI}, "resource": {resource}}
	var t tokenResponse
	if err := s.postForm(ctx, s.tokenURL, form, &t); err != nil {
		var provider *providerError
		retryable := errors.As(err, &provider) && provider.Code == "invalid_grant"
		kind, message := signInRequestFailure("token_exchange", err)
		s.recordSignInFailure(w, p, kind, message, retryable)
		return
	}
	if !hasScope(t.Scope, "chatgpt.tokens.use.direct") {
		s.failSignIn(w, p, "plan_permission_missing", core.Copy("本次授权未包含订阅使用权限，请确认账号支持并允许该权限。", "Subscription access was not granted. Confirm your plan supports it and grant access."))
		return
	}
	if t.AccessToken == "" || t.RefreshToken == "" || t.IDToken == "" || t.ExpiresIn <= 0 || t.ExpiresIn > 86400 || !strings.EqualFold(t.TokenType, "Bearer") {
		s.failSignIn(w, p, "incomplete_token_response", core.Copy("授权服务返回的信息不完整，请重新登录。", "The authorization response was incomplete. Please sign in again."))
		return
	}
	claims, err := s.verifyID(ctx, t.IDToken, clientID, p.Nonce)
	if err != nil {
		kind, message := signInRequestFailure("identity_verification", err)
		s.failSignIn(w, p, kind, message)
		return
	}
	if p.Subject != "" && claims.Subject != p.Subject {
		s.failSignIn(w, p, "account_mismatch", core.Copy("登录账号与当前绑定账号不同，请使用原账号。", "Sign in with the account already linked to this workspace."))
		return
	}
	cred := &Credential{Owner: p.Owner, Subject: claims.Subject, ClientID: clientID, IDToken: t.IDToken, AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, Scope: t.Scope, ExpiresAt: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)}
	s.mu.Lock()
	if s.epoch[p.Owner] != p.Epoch {
		s.mu.Unlock()
		callbackPage(w, p.Language, false, p.Language.Text("本次登录已取消，或已由新登录取代。", "This sign-in was canceled or replaced by a new attempt."))
		return
	}
	err = s.write(p.Owner, cred)
	if err == nil {
		s.signIns[p.Owner] = signInResult{Status: "connected", ExpiresAt: p.ExpiresAt}
	}
	s.mu.Unlock()
	if err != nil {
		s.failSignIn(w, p, "credential_storage", core.Copy("无法安全保存本机授权，请检查配置目录权限和磁盘空间。", "Could not save the local session. Check folder permissions and disk space."))
		return
	}
	callbackPage(w, p.Language, true, "")
}

func (s *Service) disconnect(w http.ResponseWriter, r *http.Request) {
	if !s.Allowed(r, true) {
		core.JSON(w, 403, map[string]any{"error": core.RequestLanguage(r).Text("本机订阅暂不可用。", "The local subscription is temporarily unavailable."), "code": "LOCAL_PROVIDER_DISABLED"})
		return
	}
	owner := s.owner(r)
	if owner == "" {
		core.JSON(w, 401, map[string]any{"error": core.RequestLanguage(r).Text("请先登录工作台。", "Sign in to your workspace first."), "code": "AUTH_REQUIRED"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch[owner]++
	delete(s.signIns, owner)
	for run := range s.active[owner] {
		run.cancel()
	}
	for k, p := range s.pending {
		if p.Owner == owner {
			delete(s.pending, k)
		}
	}
	cred, _ := s.read(owner)
	revoked := cred == nil || cred.RefreshToken == "" || s.revoke(r.Context(), cred) == nil
	if err := os.Remove(s.credentialPath(owner)); err != nil && !errors.Is(err, os.ErrNotExist) {
		core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("暂时无法断开连接，请重试。", "Could not disconnect. Please try again."), "code": "LOCAL_DISCONNECT_FAILED"})
		return
	}
	if err := os.Remove(s.registrationPath(owner)); err != nil && !errors.Is(err, os.ErrNotExist) {
		core.JSON(w, 503, map[string]any{"error": core.RequestLanguage(r).Text("暂时无法断开连接，请重试。", "Could not disconnect. Please try again."), "code": "LOCAL_DISCONNECT_FAILED"})
		return
	}
	core.JSON(w, 200, map[string]any{"ok": true, "revoked": revoked})
}

func (s *Service) revoke(parent context.Context, cred *Credential) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", s.discoveryURL, nil)
	if err != nil {
		return err
	}
	var metadata struct {
		Issuer             string `json:"issuer"`
		RevocationEndpoint string `json:"revocation_endpoint"`
	}
	if err := s.fetch(req, &metadata); err != nil {
		return err
	}
	u, err := url.Parse(metadata.RevocationEndpoint)
	if err != nil || metadata.Issuer != issuer || u.Scheme != "https" || u.Host != "auth.openai.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" {
		return errors.New("invalid OpenAI revocation endpoint")
	}
	form := url.Values{"token": {cred.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {cred.ClientID}}
	req, err = http.NewRequestWithContext(ctx, "POST", u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *s.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("OpenAI revocation returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
}

func hasScope(raw, wanted string) bool {
	for _, s := range strings.Fields(raw) {
		if s == wanted {
			return true
		}
	}
	return false
}

func (s *Service) postForm(ctx context.Context, endpoint string, form url.Values, target any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.fetch(req, target)
}

func (s *Service) fetch(req *http.Request, target any) error {
	client := *s.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var body struct {
			Error json.RawMessage `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&body)
		var code string
		if json.Unmarshal(body.Error, &code) != nil {
			var nested struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(body.Error, &nested)
			code = nested.Code
		}
		return &providerError{Status: resp.StatusCode, Code: safeOAuthCode(code)}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(target)
}

type idClaims struct {
	Subject  string `json:"sub"`
	Issuer   string `json:"iss"`
	Audience any    `json:"aud"`
	AZP      string `json:"azp"`
	Nonce    string `json:"nonce"`
	Exp      int64  `json:"exp"`
	Iat      int64  `json:"iat"`
}
type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (s *Service) verifyID(ctx context.Context, raw, clientID, nonce string) (idClaims, error) {
	var claims idClaims
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return claims, errors.New("invalid ID token")
	}
	decode := func(v string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(v) }
	headerBytes, err := decode(parts[0])
	if err != nil {
		return claims, err
	}
	var header struct {
		Alg  string `json:"alg"`
		Kid  string `json:"kid"`
		JKU  any    `json:"jku"`
		JWK  any    `json:"jwk"`
		Crit any    `json:"crit"`
		X5U  any    `json:"x5u"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Kid == "" || (header.Alg != "RS256" && header.Alg != "ES256") || header.JKU != nil || header.JWK != nil || header.Crit != nil || header.X5U != nil {
		return claims, errors.New("unsupported ID token header")
	}
	payload, err := decode(parts[1])
	if err != nil {
		return claims, err
	}
	sig, err := decode(parts[2])
	if err != nil {
		return claims, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.jwksURL, nil)
	if err != nil {
		return claims, err
	}
	var keys struct {
		Keys []jwk `json:"keys"`
	}
	if err := s.fetch(req, &keys); err != nil {
		return claims, err
	}
	hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	verified := false
	for _, key := range keys.Keys {
		if key.Kid != header.Kid || (key.Alg != "" && key.Alg != header.Alg) || (key.Use != "" && key.Use != "sig") {
			continue
		}
		switch header.Alg {
		case "RS256":
			if key.Kty != "RSA" {
				continue
			}
			nb, nerr := decode(key.N)
			eb, eerr := decode(key.E)
			if nerr != nil || eerr != nil || len(eb) == 0 || len(eb) > 4 {
				continue
			}
			e := new(big.Int).SetBytes(eb).Int64()
			if e < 3 || e > 1<<31-1 {
				continue
			}
			pub := rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e)}
			verified = rsa.VerifyPKCS1v15(&pub, crypto.SHA256, hash[:], sig) == nil
		case "ES256":
			if key.Kty != "EC" || key.Crv != "P-256" {
				continue
			}
			xb, xerr := decode(key.X)
			yb, yerr := decode(key.Y)
			if xerr != nil || yerr != nil || len(sig) != 64 {
				continue
			}
			pub := ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(xb), Y: new(big.Int).SetBytes(yb)}
			verified = pub.Curve.IsOnCurve(pub.X, pub.Y) && ecdsa.Verify(&pub, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
		}
		if verified {
			break
		}
	}
	if !verified {
		return claims, errors.New("invalid ID token signature")
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Subject == "" || claims.Issuer != issuer || claims.Nonce != nonce || claims.Exp <= time.Now().Unix() || claims.Iat <= 0 || claims.Iat > time.Now().Add(time.Minute).Unix() {
		return claims, errors.New("invalid ID token claims")
	}
	validAud := claims.Audience == clientID
	if list, ok := claims.Audience.([]any); ok {
		if len(list) > 1 && claims.AZP != clientID {
			return claims, errors.New("invalid authorized party")
		}
		for _, v := range list {
			if v == clientID {
				validAud = true
			}
		}
	}
	if !validAud {
		return claims, errors.New("invalid ID token audience")
	}
	return claims, nil
}
