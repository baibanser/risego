// Package oidc 提供 OIDC / OAuth2 授权码 + PKCE 客户端与 ID Token 校验
// （v1.7.7 阶段2）：discovery 缓存、JWKS 拉取/轮换、RS*/ES* 签名校验、
// iss/aud/exp/nbf/iat/nonce 校验，并映射到 auth.Principal。
package oidc

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
)

// Config OIDC Provider 配置。
type Config struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string // 机密客户端使用；公开客户端（PKCE）可留空
	RedirectURL  string
	Scopes       []string      // 默认 ["openid","profile","email"]
	HTTPClient   *http.Client  // 默认 10s 超时客户端（带受限重定向策略）
	ClockSkew    time.Duration // 默认 60s
	Now          func() time.Time
	// AllowInsecureHTTP 显式允许 http:// OIDC 端点（仅本地开发/测试；生产保持 false 强制 HTTPS）。
	AllowInsecureHTTP bool
}

// Discovery 发现文档所需字段。
type Discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

// Provider OIDC 客户端。
type Provider struct {
	cfg       Config
	http      *http.Client
	tokenHTTP *http.Client // 令牌交换专用：禁止重定向（SEC-01）
	disc      Discovery

	mu         sync.Mutex
	keys       []jwk
	keysAt     time.Time
	keysTTL    time.Duration // JWKS 缓存 TTL（受 Cache-Control max-age 约束，60s..1h）
	fetchAfter time.Time     // 失败/未知 kid 刷新后的冷却截止时间
	fetching   chan struct{} // 进行中的 JWKS 拉取（singleflight）
}

// New 构造 Provider：校验配置并拉取 discovery 文档（缓存）。
func New(ctx context.Context, cfg Config) (*Provider, error) {
	if strings.TrimSpace(cfg.IssuerURL) == "" || strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.RedirectURL) == "" {
		return nil, errs.NewError("invalid_argument", "oidc: IssuerURL/ClientID/RedirectURL 必填")
	}
	if err := validateEndpointURL(cfg.IssuerURL, cfg.AllowInsecureHTTP); err != nil {
		return nil, errs.NewError("invalid_argument", "oidc: 非法 IssuerURL: "+err.Error())
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "profile", "email"}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	} else {
		cp := *cfg.HTTPClient
		cfg.HTTPClient = &cp
	}
	safePolicy := safeRedirectPolicy(cfg.AllowInsecureHTTP)
	origRedirect := cfg.HTTPClient.CheckRedirect
	cfg.HTTPClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := safePolicy(req, via); err != nil {
			return err
		}
		if origRedirect != nil {
			return origRedirect(req, via)
		}
		return nil
	}
	if cfg.ClockSkew <= 0 {
		cfg.ClockSkew = 60 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	// 令牌端点请求携带 client_secret/code/code_verifier：禁止跟随任何重定向，
	// 防止 307/308 将 POST 表单重发到跨源或非预期目标（SEC-01，ADR-103）。
	tokenClient := *cfg.HTTPClient
	tokenClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	p := &Provider{cfg: cfg, http: cfg.HTTPClient, tokenHTTP: &tokenClient}
	disc, err := p.fetchDiscovery(ctx)
	if err != nil {
		return nil, err
	}
	p.disc = disc
	return p, nil
}

// validateEndpointURL 校验 OIDC 端点 scheme/host；默认仅允许 HTTPS。
func validateEndpointURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	if u.Host == "" || u.User != nil {
		return fmt.Errorf("端点缺少 host 或含 userinfo: %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !allowInsecure {
			return fmt.Errorf("仅允许 HTTPS（本地开发需显式 AllowInsecureHTTP=true）: %q", raw)
		}
	default:
		return fmt.Errorf("不支持的 scheme %q", u.Scheme)
	}
	return nil
}

// safeRedirectPolicy 限制重定向次数、禁止降级 scheme，并严格限制目标与初始请求
// 同源（scheme+host+port，SEC-01）。
func safeRedirectPolicy(allowInsecure bool) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("重定向次数过多")
		}
		if len(via) > 0 && !sameOriginURL(via[0].URL, req.URL) {
			return fmt.Errorf("禁止跨源重定向: %s -> %s", via[0].URL.Redacted(), req.URL.Redacted())
		}
		return validateEndpointURL(req.URL.String(), allowInsecure)
	}
}

// sameOriginURL 判断两个 URL 是否同源（scheme/host/port，端口按 scheme 默认值归一）。
func sameOriginURL(a, b *url.URL) bool {
	if a == nil || b == nil || !strings.EqualFold(a.Scheme, b.Scheme) || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return originPort(a) == originPort(b)
}

func originPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// Discovery 返回缓存的 discovery 文档（只读副本）。
func (p *Provider) Discovery() Discovery { return p.disc }

func (p *Provider) fetchDiscovery(ctx context.Context) (Discovery, error) {
	u := strings.TrimRight(p.cfg.IssuerURL, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Discovery{}, errs.Wrap(err, "internal_error", "oidc: 构造 discovery 请求失败")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return Discovery{}, errs.Wrap(err, "internal_error", "oidc: 获取 discovery 失败")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Discovery{}, errs.NewError("internal_error", fmt.Sprintf("oidc: discovery 状态码 %d", resp.StatusCode))
	}
	var d Discovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return Discovery{}, errs.Wrap(err, "internal_error", "oidc: discovery 解析失败")
	}
	if strings.TrimRight(d.Issuer, "/") != strings.TrimRight(p.cfg.IssuerURL, "/") {
		return Discovery{}, errs.NewError("internal_error", "oidc: discovery issuer 与配置不一致")
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "" {
		return Discovery{}, errs.NewError("internal_error", "oidc: discovery 缺少必需端点")
	}
	for name, endpoint := range map[string]string{
		"authorization_endpoint": d.AuthorizationEndpoint,
		"token_endpoint":         d.TokenEndpoint,
		"jwks_uri":               d.JWKSURI,
	} {
		if err := validateEndpointURL(endpoint, p.cfg.AllowInsecureHTTP); err != nil {
			return Discovery{}, errs.NewError("internal_error", "oidc: discovery "+name+" 非法: "+err.Error())
		}
	}
	if d.UserinfoEndpoint != "" {
		if err := validateEndpointURL(d.UserinfoEndpoint, p.cfg.AllowInsecureHTTP); err != nil {
			return Discovery{}, errs.NewError("internal_error", "oidc: discovery userinfo_endpoint 非法: "+err.Error())
		}
	}
	return d, nil
}

// RandomState 生成 state/nonce 随机串（32 字节 base64url）。
func RandomState() (string, error) { return randomToken(32) }

// NewPKCE 生成 PKCE code_verifier 与 S256 code_challenge。
func NewPKCE() (verifier, challenge string, err error) {
	verifier, err = randomToken(32)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", errs.Wrap(err, "internal_error", "oidc: 随机数生成失败")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// AuthCodeURL 构造授权码 + PKCE(S256) 授权 URL。
func (p *Provider) AuthCodeURL(state, nonce, codeChallenge string) (string, error) {
	if state == "" || nonce == "" || codeChallenge == "" {
		return "", errs.NewError("invalid_argument", "oidc: state/nonce/code_challenge 不能为空")
	}
	u, err := url.Parse(p.disc.AuthorizationEndpoint)
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "oidc: 授权端点非法")
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", p.cfg.RedirectURL)
	q.Set("scope", strings.Join(p.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Token 令牌端响应。
type Token struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
}

// Exchange 以授权码 + PKCE verifier 交换令牌。
func (p *Provider) Exchange(ctx context.Context, code, codeVerifier string) (*Token, error) {
	if code == "" {
		return nil, errs.NewError("invalid_argument", "oidc: code 不能为空")
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", p.cfg.RedirectURL)
	form.Set("client_id", p.cfg.ClientID)
	if p.cfg.ClientSecret != "" {
		form.Set("client_secret", p.cfg.ClientSecret)
	}
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.disc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "oidc: 构造 token 请求失败")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := p.tokenHTTP.Do(req)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "oidc: token 请求失败")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "oidc: 读取 token 响应失败")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errs.NewError("unauthorized", fmt.Sprintf("oidc: token 交换失败（HTTP %d）", resp.StatusCode))
	}
	var tok Token
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, errs.Wrap(err, "internal_error", "oidc: token 响应解析失败")
	}
	if tok.AccessToken == "" || tok.IDToken == "" {
		return nil, errs.NewError("unauthorized", "oidc: token 响应缺少 access_token/id_token")
	}
	return &tok, nil
}

// Claims 校验通过的 ID Token 声明。
type Claims struct {
	Subject           string
	Issuer            string
	Audience          []string
	Expiry            time.Time
	IssuedAt          time.Time
	NotBefore         time.Time
	Nonce             string
	Email             string
	Name              string
	PreferredUsername string
	Raw               map[string]any
}

// Principal 将 claims 映射为框架认证主体。
func (c *Claims) Principal() *auth.Principal {
	p := &auth.Principal{}
	username := c.PreferredUsername
	if username == "" {
		username = c.Name
	}
	if username == "" {
		username = c.Subject
	}
	p.Username = username
	if id, err := strconv.ParseInt(c.Subject, 10, 64); err == nil {
		p.ID = id
	}
	p.Extra = map[string]any{
		"sub":    c.Subject,
		"iss":    c.Issuer,
		"email":  c.Email,
		"name":   c.Name,
		"nonce":  c.Nonce,
		"claims": c.Raw,
	}
	return p
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ"`
}

// VerifyIDToken 校验 ID Token 签名与标准声明；nonce 非空时要求严格匹配。
func (p *Provider) VerifyIDToken(ctx context.Context, rawToken, nonce string) (*Claims, error) {
	if len(rawToken) == 0 || len(rawToken) > maxIDTokenLen {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 长度非法")
	}
	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 格式非法")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errs.NewError("unauthorized", "oidc: ID Token header 解码失败")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errs.NewError("unauthorized", "oidc: ID Token payload 解码失败")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 签名解码失败")
	}
	var hdr jwtHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil || hdr.Alg == "" || strings.EqualFold(hdr.Alg, "none") {
		return nil, errs.NewError("unauthorized", "oidc: ID Token alg 非法")
	}
	key, err := p.signingKey(ctx, hdr.Kid, hdr.Alg)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(hdr.Alg, key, []byte(parts[0]+"."+parts[1]), sig); err != nil {
		return nil, errs.Wrap(err, "unauthorized", "oidc: ID Token 签名校验失败")
	}
	claims, err := p.parseClaims(payloadBytes, nonce)
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// Callback 交换授权码并校验 ID Token（常用回调入口）。
// state/nonce 生成后必须由业务绑定浏览器会话并按单次消费语义校验（可用
// StateStore/NewLoginState + AuthCodeURLWithState）；本方法要求非空 codeVerifier
// 与 nonce，防止 PKCE/nonce 被省略。
func (p *Provider) Callback(ctx context.Context, code, codeVerifier, nonce string) (*Token, *Claims, error) {
	if code == "" || codeVerifier == "" || nonce == "" {
		return nil, nil, errs.NewError("invalid_argument", "oidc: Callback 需要非空 code/code_verifier/nonce")
	}
	tok, err := p.Exchange(ctx, code, codeVerifier)
	if err != nil {
		return nil, nil, err
	}
	claims, err := p.VerifyIDToken(ctx, tok.IDToken, nonce)
	if err != nil {
		return nil, nil, err
	}
	return tok, claims, nil
}

func (p *Provider) parseClaims(payload []byte, nonce string) (*Claims, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, errs.NewError("unauthorized", "oidc: ID Token payload 解析失败")
	}
	now := p.cfg.Now()
	iss, _ := raw["iss"].(string)
	if strings.TrimRight(iss, "/") != strings.TrimRight(p.cfg.IssuerURL, "/") {
		return nil, errs.NewError("unauthorized", "oidc: ID Token iss 不匹配")
	}
	sub, _ := raw["sub"].(string)
	if sub == "" {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 缺少 sub")
	}
	aud, err := parseAudience(raw["aud"])
	if err != nil {
		return nil, err
	}
	foundAud := false
	for _, a := range aud {
		if a == p.cfg.ClientID {
			foundAud = true
		}
	}
	if !foundAud {
		return nil, errs.NewError("unauthorized", "oidc: ID Token aud 不匹配 client_id")
	}
	azp, _ := raw["azp"].(string)
	if len(aud) > 1 && azp == "" {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 多 audience 缺少 azp")
	}
	if azp != "" && azp != p.cfg.ClientID {
		return nil, errs.NewError("unauthorized", "oidc: ID Token azp 不匹配 client_id")
	}
	exp, ok := numericDate(raw["exp"])
	if !ok {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 缺少 exp")
	}
	if now.After(exp.Add(p.cfg.ClockSkew)) {
		return nil, errs.NewError("unauthorized", "oidc: ID Token 已过期")
	}
	var iat, nbf time.Time
	if v, ok := numericDate(raw["iat"]); ok {
		iat = v
		if v.After(now.Add(p.cfg.ClockSkew)) {
			return nil, errs.NewError("unauthorized", "oidc: ID Token iat 晚于当前时间")
		}
	}
	if v, ok := raw["nbf"]; ok && v != nil {
		t, ok := numericDate(v)
		if !ok {
			return nil, errs.NewError("unauthorized", "oidc: ID Token nbf 非法")
		}
		nbf = t
		if now.Add(p.cfg.ClockSkew).Before(t) {
			return nil, errs.NewError("unauthorized", "oidc: ID Token 尚未生效")
		}
	}
	tokenNonce, _ := raw["nonce"].(string)
	if nonce != "" && subtle.ConstantTimeCompare([]byte(tokenNonce), []byte(nonce)) != 1 {
		return nil, errs.NewError("unauthorized", "oidc: ID Token nonce 不匹配")
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	return &Claims{
		Subject:           sub,
		Issuer:            iss,
		Audience:          aud,
		Expiry:            exp,
		IssuedAt:          iat,
		NotBefore:         nbf,
		Nonce:             tokenNonce,
		Email:             str("email"),
		Name:              str("name"),
		PreferredUsername: str("preferred_username"),
		Raw:               raw,
	}, nil
}

func parseAudience(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil, errs.NewError("unauthorized", "oidc: ID Token aud 非法")
		}
		return []string{x}, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, errs.NewError("unauthorized", "oidc: ID Token aud 含非字符串项")
			}
			out = append(out, s)
		}
		if len(out) == 0 {
			return nil, errs.NewError("unauthorized", "oidc: ID Token aud 为空")
		}
		return out, nil
	default:
		return nil, errs.NewError("unauthorized", "oidc: ID Token 缺少 aud")
	}
}

func numericDate(v any) (time.Time, bool) {
	var sec float64
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return time.Time{}, false
		}
		sec = f
	case float64:
		sec = x
	case int64:
		sec = float64(x)
	default:
		return time.Time{}, false
	}
	whole := int64(sec)
	nsec := int64((sec - float64(whole)) * 1e9)
	return time.Unix(whole, nsec).UTC(), true
}

// ---- JWKS / 签名校验 ----

type jwkSet struct {
	Keys []jwk `json:"keys"`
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

const (
	jwksCacheTTL      = 5 * time.Minute
	jwksMinTTL        = 60 * time.Second
	jwksMaxTTL        = time.Hour
	jwksFetchCooldown = 5 * time.Second
	maxIDTokenLen     = 16 << 10
)

func (p *Provider) signingKey(ctx context.Context, kid, alg string) (crypto.PublicKey, error) {
	for {
		now := p.cfg.Now()
		p.mu.Lock()
		ttl := p.keysTTL
		if ttl <= 0 {
			ttl = jwksCacheTTL
		}
		if key, ok := matchKey(p.keys, kid, alg); ok && now.Sub(p.keysAt) < ttl {
			p.mu.Unlock()
			return key, nil
		}
		if ch := p.fetching; ch != nil {
			p.mu.Unlock()
			select {
			case <-ch:
				continue // 其他请求已完成刷新，重新检查缓存/冷却
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if !p.fetchAfter.IsZero() && now.Before(p.fetchAfter) {
			p.mu.Unlock()
			return nil, errs.NewError("unauthorized", "oidc: JWKS 刷新冷却中，请稍后重试")
		}
		ch := make(chan struct{})
		p.fetching = ch
		p.mu.Unlock()

		fresh, ttl, err := p.fetchJWKS(ctx)
		now = p.cfg.Now()
		p.mu.Lock()
		if err != nil {
			p.fetchAfter = now.Add(jwksFetchCooldown)
			p.fetching = nil
			close(ch)
			p.mu.Unlock()
			return nil, err
		}
		p.keys, p.keysAt, p.keysTTL = fresh, now, ttl
		key, ok := matchKey(fresh, kid, alg)
		if !ok {
			// 成功拉取但无匹配 kid：进入冷却，防止未知 kid 放大外呼。
			p.fetchAfter = now.Add(jwksFetchCooldown)
		}
		p.fetching = nil
		close(ch)
		p.mu.Unlock()
		if !ok {
			return nil, errs.NewError("unauthorized", "oidc: JWKS 中未找到匹配的签名密钥")
		}
		return key, nil
	}
}

func (p *Provider) fetchJWKS(ctx context.Context) ([]jwk, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.disc.JWKSURI, nil)
	if err != nil {
		return nil, 0, errs.Wrap(err, "internal_error", "oidc: 构造 JWKS 请求失败")
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, 0, errs.Wrap(err, "internal_error", "oidc: 获取 JWKS 失败")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, errs.NewError("internal_error", fmt.Sprintf("oidc: JWKS 状态码 %d", resp.StatusCode))
	}
	var set jwkSet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&set); err != nil {
		return nil, 0, errs.Wrap(err, "internal_error", "oidc: JWKS 解析失败")
	}
	return set.Keys, jwksTTLFromHeader(resp.Header.Get("Cache-Control")), nil
}

// jwksTTLFromHeader 解析 Cache-Control max-age 并夹在 60s..1h；缺省/非法回退 5m。
func jwksTTLFromHeader(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.EqualFold(part, "no-store") || strings.EqualFold(part, "no-cache") {
			return jwksMinTTL
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "max-age") {
			continue
		}
		n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(val), `"`))
		if err != nil || n < 0 {
			return jwksCacheTTL
		}
		d := time.Duration(n) * time.Second
		if d < jwksMinTTL {
			return jwksMinTTL
		}
		if d > jwksMaxTTL {
			return jwksMaxTTL
		}
		return d
	}
	return jwksCacheTTL
}

func matchKey(keys []jwk, kid, alg string) (crypto.PublicKey, bool) {
	for _, k := range keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Alg != "" && k.Alg != alg {
			continue
		}
		if kid != "" && k.Kid != kid {
			continue
		}
		pub, err := k.publicKey()
		if err == nil {
			return pub, true
		}
	}
	if kid == "" && len(keys) == 1 {
		k := keys[0]
		// 兜底分支复用同一 Use/Alg 过滤，避免跳过非 sig 或算法不匹配的密钥（SEC P3）。
		if k.Use != "" && k.Use != "sig" {
			return nil, false
		}
		if k.Alg != "" && k.Alg != alg {
			return nil, false
		}
		if pub, err := k.publicKey(); err == nil {
			return pub, true
		}
	}
	return nil, false
}

func (k jwk) publicKey() (crypto.PublicKey, error) {
	switch k.Kty {
	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, err
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, err
		}
		e := new(big.Int).SetBytes(eb)
		if !e.IsInt64() || e.Int64() < 3 || e.Int64()%2 == 0 {
			return nil, fmt.Errorf("非法 RSA e")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e.Int64())}
		if pub.N.BitLen() < 2048 {
			return nil, fmt.Errorf("RSA 密钥长度不足 2048")
		}
		return pub, nil
	case "EC":
		var curve elliptic.Curve
		var size int
		switch k.Crv {
		case "P-256":
			curve, size = elliptic.P256(), 32
		case "P-384":
			curve, size = elliptic.P384(), 48
		case "P-521":
			curve, size = elliptic.P521(), 66
		default:
			return nil, fmt.Errorf("不支持的 EC 曲线 %q", k.Crv)
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, err
		}
		yb, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, err
		}
		if len(xb) == 0 || len(xb) > size || len(yb) == 0 || len(yb) > size {
			return nil, fmt.Errorf("EC 坐标长度非法")
		}
		// SEC1 未压缩点：0x04 || X || Y；ParseUncompressedPublicKey 负责在曲线上校验
		// （Go 1.26+ 推荐的替代已弃用的 IsOnCurve / PublicKey.X/Y 直接构造）。
		uncompressed := make([]byte, 1+2*size)
		uncompressed[0] = 4
		copy(uncompressed[1+size-len(xb):1+size], xb)
		copy(uncompressed[1+2*size-len(yb):], yb)
		pub, err := ecdsa.ParseUncompressedPublicKey(curve, uncompressed)
		if err != nil {
			return nil, err
		}
		return pub, nil
	default:
		return nil, fmt.Errorf("不支持的 kty %q", k.Kty)
	}
}

func verifySignature(alg string, key crypto.PublicKey, signingInput, sig []byte) error {
	var h crypto.Hash
	var hashFn func() hashWriter
	switch alg {
	case "RS256", "ES256":
		h = crypto.SHA256
		hashFn = func() hashWriter { return sha256.New() }
	case "RS384", "ES384":
		h = crypto.SHA384
		hashFn = func() hashWriter { return sha512.New384() }
	case "RS512", "ES512":
		h = crypto.SHA512
		hashFn = func() hashWriter { return sha512.New() }
	default:
		return fmt.Errorf("不支持的 alg %q", alg)
	}
	hasher := hashFn()
	_, _ = hasher.Write(signingInput)
	digest := hasher.Sum(nil)
	switch alg[:2] {
	case "RS":
		pub, ok := key.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("alg %s 需要 RSA 公钥", alg)
		}
		return rsa.VerifyPKCS1v15(pub, h, digest, sig)
	case "ES":
		pub, ok := key.(*ecdsa.PublicKey)
		if !ok {
			return fmt.Errorf("alg %s 需要 EC 公钥", alg)
		}
		// RFC 7518：ES256/ES384/ES512 必须分别搭配 P-256/P-384/P-521。
		wantCurve := map[string]elliptic.Curve{
			"ES256": elliptic.P256(),
			"ES384": elliptic.P384(),
			"ES512": elliptic.P521(),
		}[alg]
		if wantCurve == nil || pub.Curve != wantCurve {
			return fmt.Errorf("alg %s 与公钥曲线不匹配", alg)
		}
		size := (pub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return fmt.Errorf("ECDSA 签名长度非法")
		}
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		if !ecdsa.Verify(pub, digest, r, s) {
			return fmt.Errorf("ECDSA 签名校验失败")
		}
		return nil
	}
	return fmt.Errorf("不支持的 alg %q", alg)
}

type hashWriter interface {
	Write([]byte) (int, error)
	Sum([]byte) []byte
}
