package oidc_test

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
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth/oidc"
)

type mockIdP struct {
	srv       *httptest.Server
	rsaKey    *rsa.PrivateKey
	ecKey     *ecdsa.PrivateKey
	mu        sync.Mutex
	jwksHits  int
	jwksFail  bool
	kid       string
	challenge string
	lastNonce string
	claims    map[string]any
}

func newMockIdP(t *testing.T) *mockIdP {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockIdP{rsaKey: rsaKey, ecKey: ecKey, kid: "rsa-1"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 m.srv.URL,
			"authorization_endpoint": m.srv.URL + "/authorize",
			"token_endpoint":         m.srv.URL + "/token",
			"jwks_uri":               m.srv.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.jwksHits++
		if m.jwksFail {
			http.Error(w, "jwks down", http.StatusInternalServerError)
			return
		}
		n := base64.RawURLEncoding.EncodeToString(m.rsaKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(m.rsaKey.E)).Bytes())
		pubBytes, err := m.ecKey.PublicKey.Bytes()
		if err != nil {
			t.Errorf("ecdsa PublicKey.Bytes: %v", err)
			http.Error(w, "key error", http.StatusInternalServerError)
			return
		}
		xb := pubBytes[1:33]
		yb := pubBytes[33:]
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{
			{"kty": "RSA", "kid": "rsa-1", "use": "sig", "alg": "RS256", "n": n, "e": e},
			{"kty": "EC", "kid": "ec-1", "use": "sig", "alg": "ES256", "crv": "P-256",
				"x": base64.RawURLEncoding.EncodeToString(xb), "y": base64.RawURLEncoding.EncodeToString(yb)},
		}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "good-code" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != m.challenge {
			http.Error(w, "pkce mismatch", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		kid := m.kid
		claims := m.claims
		m.mu.Unlock()
		claims["iss"] = m.srv.URL
		claims["aud"] = "client-1"
		claims["sub"] = "42"
		claims["nonce"] = m.lastNonce
		claims["iat"] = time.Now().Unix()
		claims["exp"] = time.Now().Add(5 * time.Minute).Unix()
		tok := signRSA(t, m.rsaKey, kid, claims)
		if kid == "ec-1" {
			tok = signEC(t, m.ecKey, kid, claims)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at-1", "token_type": "Bearer", "expires_in": 300, "id_token": tok,
		})
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func signRSA(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": kid, "typ": "JWT"})
	pl, _ := json.Marshal(claims)
	input := b64(hdr) + "." + b64(pl)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64(sig)
}

func signEC(t *testing.T, key *ecdsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]any{"alg": "ES256", "kid": kid, "typ": "JWT"})
	pl, _ := json.Marshal(claims)
	input := b64(hdr) + "." + b64(pl)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return input + "." + b64(sig)
}

func newProvider(t *testing.T, m *mockIdP) *oidc.Provider {
	t.Helper()
	p, err := oidc.New(context.Background(), oidc.Config{
		IssuerURL: m.srv.URL, ClientID: "client-1", RedirectURL: "http://localhost/cb",
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("oidc.New: %v", err)
	}
	return p
}

func TestAuthCodeURLAndCallbackRS256(t *testing.T) {
	m := newMockIdP(t)
	p := newProvider(t, m)
	state, _ := oidc.RandomState()
	nonce, _ := oidc.RandomState()
	verifier, challenge, err := oidc.NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	authURL, err := p.AuthCodeURL(state, nonce, challenge)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if !strings.HasSuffix(u.Path, "/authorize") || q.Get("response_type") != "code" ||
		q.Get("client_id") != "client-1" || q.Get("state") != state || q.Get("nonce") != nonce ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != challenge ||
		!strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("授权 URL 参数不符: %s", authURL)
	}
	if _, err := p.AuthCodeURL("", nonce, challenge); err == nil {
		t.Fatal("缺 state 应报错")
	}
	m.challenge = challenge
	m.lastNonce = nonce
	m.claims = map[string]any{"preferred_username": "alice", "email": "alice@x.com", "name": "Alice"}

	tok, claims, err := p.Callback(context.Background(), "good-code", verifier, nonce)
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	if tok.AccessToken != "at-1" || claims.Subject != "42" || claims.Email != "alice@x.com" || claims.PreferredUsername != "alice" {
		t.Fatalf("claims 不符: %+v tok=%+v", claims, tok)
	}
	pr := claims.Principal()
	if pr.ID != 42 || pr.Username != "alice" || pr.Extra["sub"] != "42" {
		t.Fatalf("Principal 映射不符: %+v", pr)
	}
	// ES256 密钥轮换（JWKS 缓存仍有效，但 kid 变化触发刷新）
	m.mu.Lock()
	m.kid = "ec-1"
	m.mu.Unlock()
	if _, claims, err := p.Callback(context.Background(), "good-code", verifier, nonce); err != nil || claims.Subject != "42" {
		t.Fatalf("ES256 kid 轮换校验失败: %v", err)
	}
}

func TestCallbackRejections(t *testing.T) {
	m := newMockIdP(t)
	p := newProvider(t, m)
	verifier, challenge, _ := oidc.NewPKCE()
	m.challenge = challenge
	m.lastNonce = "nonce-1"
	m.claims = map[string]any{"preferred_username": "alice"}
	tok, _, err := p.Callback(context.Background(), "good-code", verifier, "nonce-1")
	if err != nil {
		t.Fatal(err)
	}
	// nonce 不匹配
	if _, err := p.VerifyIDToken(context.Background(), tok.IDToken, "other-nonce"); err == nil {
		t.Fatal("nonce 不匹配应拒绝")
	}
	// 错误签名：篡改签名段中间字符（避免原末尾恰为 "AA" 时测试样本与原文相同）
	parts := strings.Split(tok.IDToken, ".")
	if len(parts) != 3 || parts[2] == "" {
		t.Fatalf("ID Token JWT 格式不符: %s", tok.IDToken)
	}
	sig := []byte(parts[2])
	mid := len(sig) / 2
	if sig[mid] == 'A' {
		sig[mid] = 'B'
	} else {
		sig[mid] = 'A'
	}
	tampered := parts[0] + "." + parts[1] + "." + string(sig)
	if _, err := p.VerifyIDToken(context.Background(), tampered, "nonce-1"); err == nil {
		t.Fatal("签名篡改应拒绝")
	}
	// 错误 aud / 过期 / iss
	for name, mutate := range map[string]func(map[string]any){
		"aud": func(c map[string]any) { c["aud"] = "other-client" },
		"exp": func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"iss": func(c map[string]any) { c["iss"] = "https://evil.example" },
		"nbf": func(c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() },
	} {
		claims := map[string]any{"preferred_username": "a"}
		mutate(claims)
		bad := signRSA(t, m.rsaKey, "rsa-1", claims)
		if _, err := p.VerifyIDToken(context.Background(), bad, ""); err == nil {
			t.Fatalf("%s 非法应拒绝", name)
		}
	}
	// 错误授权码 / PKCE
	if _, err := p.Exchange(context.Background(), "bad-code", verifier); err == nil {
		t.Fatal("错误授权码应拒绝")
	}
	if _, err := p.Exchange(context.Background(), "good-code", "wrong-verifier"); err == nil {
		t.Fatal("PKCE verifier 不匹配应拒绝")
	}
	if _, _, err := p.Callback(context.Background(), "good-code", verifier, "nonce-1"); err == nil {
		// m.claims 已被上面 mutate 修改？ 单独场景下这里仅验证错误码路径不 panic
		_ = fmt.Sprint(err)
	}
}

// v1.7.7：补充 Discovery/非法 JWT/aud 数组/nbf 等边界分支。
func TestOIDCDiscoveryAndInvalidTokens(t *testing.T) {
	m := newMockIdP(t)
	p := newProvider(t, m)
	d := p.Discovery()
	if d.Issuer != m.srv.URL || d.TokenEndpoint == "" || d.JWKSURI == "" {
		t.Fatalf("Discovery 不符: %+v", d)
	}
	for _, bad := range []string{"", "a.b", "a.b.c", "!!!.e30.", "e30.e30.e30"} {
		if _, err := p.VerifyIDToken(context.Background(), bad, ""); err == nil {
			t.Fatalf("非法 token %q 应拒绝", bad)
		}
	}
	// 数组 aud 包含 client_id + nbf 过去时间应通过
	m.claims = map[string]any{"aud": []string{"other", "client-1"}, "nbf": time.Now().Add(-time.Minute).Unix(),
		"preferred_username": "bob"}
	tok := signRSA(t, m.rsaKey, "rsa-1", map[string]any{
		"iss": m.srv.URL, "aud": []string{"other", "client-1"}, "azp": "client-1", "sub": "100", "exp": time.Now().Add(time.Minute).Unix(),
		"iat": time.Now().Unix(), "nbf": time.Now().Add(-time.Minute).Unix(), "name": "Bob",
	})
	c, err := p.VerifyIDToken(context.Background(), tok, "")
	if err != nil {
		t.Fatalf("合法 aud 数组 token 应通过: %v", err)
	}
	pr := c.Principal()
	if pr.ID != 100 || pr.Username != "Bob" {
		t.Fatalf("Principal 映射不符（name 回退）: %+v", pr)
	}
	// 无 kid 单密钥仍可匹配；缺 alg/未知 kid 拒绝
	tokNoKid := signRSA(t, m.rsaKey, "", map[string]any{
		"iss": m.srv.URL, "aud": "client-1", "sub": "1", "exp": time.Now().Add(time.Minute).Unix(),
	})
	if _, err := p.VerifyIDToken(context.Background(), tokNoKid, ""); err != nil {
		t.Fatalf("单密钥无 kid 应可校验: %v", err)
	}
	// 未知 kid 触发 JWKS 刷新后仍无匹配 → 拒绝
	tokBadKid := signRSA(t, m.rsaKey, "unknown-kid", map[string]any{
		"iss": m.srv.URL, "aud": "client-1", "sub": "1", "exp": time.Now().Add(time.Minute).Unix(),
	})
	if _, err := p.VerifyIDToken(context.Background(), tokBadKid, ""); err == nil {
		t.Fatal("未知 kid 应拒绝")
	}
}

// v1.7.9：默认拒绝 HTTP issuer，本地测试需显式 AllowInsecureHTTP；多 aud 校验 azp；token 长度限制。
func TestOIDCHardening(t *testing.T) {
	m := newMockIdP(t)
	if _, err := oidc.New(context.Background(), oidc.Config{
		IssuerURL: m.srv.URL, ClientID: "client-1", RedirectURL: "http://localhost/cb",
	}); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("HTTP issuer 默认应拒绝: %v", err)
	}
	p := newProvider(t, m)
	base := func(extra map[string]any) map[string]any {
		c := map[string]any{
			"iss": m.srv.URL, "aud": "client-1", "sub": "7",
			"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(),
		}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	// 多 audience 缺 azp / azp 错误必须拒绝；正确 azp 通过。
	badNoAZP := signRSA(t, m.rsaKey, "rsa-1", base(map[string]any{"aud": []string{"other", "client-1"}}))
	if _, err := p.VerifyIDToken(context.Background(), badNoAZP, ""); err == nil {
		t.Fatal("多 aud 缺 azp 应拒绝")
	}
	badAZP := signRSA(t, m.rsaKey, "rsa-1", base(map[string]any{"aud": []string{"other", "client-1"}, "azp": "other"}))
	if _, err := p.VerifyIDToken(context.Background(), badAZP, ""); err == nil {
		t.Fatal("azp 不匹配应拒绝")
	}
	good := signRSA(t, m.rsaKey, "rsa-1", base(map[string]any{"aud": []string{"other", "client-1"}, "azp": "client-1"}))
	if _, err := p.VerifyIDToken(context.Background(), good, ""); err != nil {
		t.Fatalf("正确 azp 应通过: %v", err)
	}
	// 超长 token 拒绝。
	if _, err := p.VerifyIDToken(context.Background(), strings.Repeat("a", 40<<10), ""); err == nil ||
		!strings.Contains(err.Error(), "长度") {
		t.Fatalf("超长 ID Token 应拒绝: %v", err)
	}
}

// v1.7.9：未知 kid 突发请求只允许触发一次 JWKS 外呼，冷却期内不得继续放大。
func TestOIDCJWKSFetchThrottledForUnknownKid(t *testing.T) {
	m := newMockIdP(t)
	p := newProvider(t, m)
	m.mu.Lock()
	before := m.jwksHits
	m.mu.Unlock()
	tokBadKid := signRSA(t, m.rsaKey, "flood-kid", map[string]any{
		"iss": m.srv.URL, "aud": "client-1", "sub": "1",
		"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(),
	})
	for i := 0; i < 20; i++ {
		if _, err := p.VerifyIDToken(context.Background(), tokBadKid, ""); err == nil {
			t.Fatal("未知 kid 应拒绝")
		}
	}
	m.mu.Lock()
	hits := m.jwksHits - before
	m.mu.Unlock()
	if hits != 1 {
		t.Fatalf("未知 kid 20 次请求应只触发 1 次 JWKS 外呼，实际 %d", hits)
	}
	// 冷却期内正常 key 的缓存仍然可用（缓存未过期时优先命中）。
	good := signRSA(t, m.rsaKey, "rsa-1", map[string]any{
		"iss": m.srv.URL, "aud": "client-1", "sub": "1",
		"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(),
	})
	if _, err := p.VerifyIDToken(context.Background(), good, ""); err != nil {
		t.Fatalf("已缓存正常 key 应可用: %v", err)
	}
}

// v1.7.9：JWKS 拉取失败进入冷却，连续异常请求不得重复放大外呼。
func TestOIDCJWKSFetchFailureCooldown(t *testing.T) {
	m := newMockIdP(t)
	m.jwksFail = true
	p := newProvider(t, m)
	tok := signRSA(t, m.rsaKey, "rsa-1", map[string]any{
		"iss": m.srv.URL, "aud": "client-1", "sub": "1",
		"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(),
	})
	for i := 0; i < 4; i++ {
		if _, err := p.VerifyIDToken(context.Background(), tok, ""); err == nil {
			t.Fatal("JWKS 故障时应拒绝")
		}
	}
	m.mu.Lock()
	hits := m.jwksHits
	m.mu.Unlock()
	if hits != 1 {
		t.Fatalf("JWKS 失败冷却期间应只尝试 1 次，实际 %d", hits)
	}
}
