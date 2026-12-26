// Package auth 提供认证与授权（S07/总纲 §10）：
// JWT 仅 HS256/RS256 白名单（alg 混淆拒绝、exp 必校验、aud 可选、密钥最小长度）；
// Cookie + Session 为 Web 默认，JWT 仅用于 API Token/移动端；
// 授权 v1 只有 Policy：auth.Can(ctx, "user.update") + RequirePermission 中间件。
package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// ---- Principal 与 Policy ----

// Principal 认证主体（挂接 ctx.User()）。
type Principal struct {
	ID          int64    `json:"id"`
	Username    string   `json:"username"`
	Permissions []string `json:"permissions"` // 如 "user.update"；"*" 为全量
	Extra       map[string]any
}

// policyKey 经 ctx 传递当前主体（auth.Can 的查找源）。
// 说明：主体经中间件挂接到 ctx 属「请求级身份信息」，
// 与 D10 的「事务不经 ctx」无冲突。
type policyKey struct{}

// WithUser 将主体放入 ctx（TokenAuth/Session 认证中间件调用）。
func WithUser(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

// WithContext 将主体写入标准 context（等价 WithUser(ctx, p)）。
// 供根包 Context.SetUser 通过结构化接口同步主体上下文而不反向导入 auth 包（ADR-102）。
// p 为 nil 时等价 ClearContext（写入匿名主体）。
func (p *Principal) WithContext(ctx context.Context) context.Context {
	if p == nil {
		return WithUser(ctx, nil)
	}
	return WithUser(ctx, p)
}

// ClearContext 返回清除当前主体后的 context（写入 nil 主体，auth.CurrentUser 返回 nil、
// auth.Can 拒绝）：供根包 Context.SetUser(nil) 与切换到非 Principal 主体时清除旧权限
// （SEC-02，ADR-103）。
func (p *Principal) ClearContext(ctx context.Context) context.Context {
	return WithUser(ctx, nil)
}

// CurrentUser 取当前主体（可能为 nil）。
func CurrentUser(ctx context.Context) *Principal {
	p, _ := ctx.Value(policyKey{}).(*Principal)
	return p
}

// Policy 授权策略接口（v1.7.0，ADR-025）：实例级策略由 bootstrap 显式注入中间件，
// 避免多 App/测试共享全局可变状态。默认实现为 Permissions 集合（含 "*" 通配）。
type Policy interface {
	Can(ctx context.Context, action string) bool
}

// PolicyFunc 函数式策略适配器。
type PolicyFunc func(ctx context.Context, action string) bool

// Can 实现 Policy。
func (f PolicyFunc) Can(ctx context.Context, action string) bool {
	if f == nil {
		return false
	}
	return f(ctx, action)
}

type permissionPolicy struct{}

func (permissionPolicy) Can(ctx context.Context, action string) bool { return defaultCan(ctx, action) }

// DefaultPolicy 返回内置 Permissions 集合判定策略（新代码推荐显式传入中间件）。
func DefaultPolicy() Policy { return permissionPolicy{} }

var (
	canPolicyMu sync.RWMutex
	canPolicy   Policy = permissionPolicy{}
)

// SetCanFunc 注入全局自定义策略（兼容旧 API，bootstrap 启动期调用一次）。
// Deprecated: 使用 middleware.RequirePermissionWithPolicy(policy, action) 显式注入实例级
// auth.Policy（v1.7.0，ADR-025）；本函数保留至主版本移除（v2.x 不删除公开 API），内部以读写锁
// 保证并发安全。注意：它是进程级全局状态，多 App 共进程时存在跨 App 策略串扰，禁止新代码使用。
func SetCanFunc(fn func(ctx context.Context, action string) bool) {
	canPolicyMu.Lock()
	defer canPolicyMu.Unlock()
	if fn == nil {
		canPolicy = permissionPolicy{}
		return
	}
	canPolicy = PolicyFunc(fn)
}

// Can 授权判定（总纲 §10）：默认按 Permissions 集合（含 "*" 通配）；
// 兼容路径经 SetCanFunc 自定义全局策略（并发安全）。
// Deprecated: 新代码优先使用 middleware.RequirePermissionWithPolicy 注入实例级策略（ADR-025/ADR-103）；
// 默认全局策略在多 App 共进程场景会跨 App 共享，RequirePermissionWithPolicy(nil, ...) 仅保留兼容，
// 多 App 应用 MUST 显式传入 Policy。
func Can(ctx context.Context, action string) bool {
	canPolicyMu.RLock()
	p := canPolicy
	canPolicyMu.RUnlock()
	if p == nil {
		p = permissionPolicy{}
	}
	return p.Can(ctx, action)
}

func defaultCan(ctx context.Context, action string) bool {
	p := CurrentUser(ctx)
	if p == nil {
		return false
	}
	for _, perm := range p.Permissions {
		if perm == "*" || perm == action {
			return true
		}
	}
	return false
}

// RequirePermission 授权中间件见 middleware 包（auth.RequirePermission(action)）。

// ---- JWT（S07） ----

// JWTAlg 白名单算法（S07：仅 HS256/RS256）。
type JWTAlg string

const (
	HS256 JWTAlg = "HS256"
	RS256 JWTAlg = "RS256"
)

// Claims 最小声明集。
// v1.6.1（ADR-024）：exp/iat 按 RFC 7519 NumericDate 输出 Unix 秒数字，
// 解析兼容数字与旧版 RFC3339 字符串；aud 解析支持字符串或字符串数组。
// v1.7.3（S-02）：新增 nbf（NotBefore）、jti（ID）与 Extra 自定义声明透传。
type Claims struct {
	Subject   string         `json:"sub"`
	ExpiresAt time.Time      `json:"exp"`
	IssuedAt  time.Time      `json:"iat"`
	NotBefore time.Time      `json:"nbf,omitempty"`
	ID        string         `json:"jti,omitempty"`
	Audience  string         `json:"aud,omitempty"`
	Extra     map[string]any `json:"-"` // 非标准声明透传（解码时收集）

	audiences []string // 解析得到的受众列表（字符串或数组）
}

type claimsWire struct {
	Subject   string `json:"sub"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat,omitempty"`
	NotBefore int64  `json:"nbf,omitempty"`
	ID        string `json:"jti,omitempty"`
	Audience  any    `json:"aud,omitempty"`
}

// MarshalJSON 以 NumericDate 输出 exp/iat/nbf。
func (c Claims) MarshalJSON() ([]byte, error) {
	w := claimsWire{Subject: c.Subject, ExpiresAt: c.ExpiresAt.Unix(), ID: c.ID}
	if !c.IssuedAt.IsZero() {
		w.IssuedAt = c.IssuedAt.Unix()
	}
	if !c.NotBefore.IsZero() {
		w.NotBefore = c.NotBefore.Unix()
	}
	if len(c.audiences) > 0 {
		w.Audience = c.audiences
	} else if c.Audience != "" {
		w.Audience = c.Audience
	}
	base, err := json.Marshal(w)
	if err != nil || len(c.Extra) == 0 {
		return base, err
	}
	var m map[string]any
	if err := json.Unmarshal(base, &m); err != nil {
		return nil, err
	}
	for k, v := range c.Extra {
		switch k {
		case "sub", "exp", "iat", "nbf", "aud", "jti":
			continue // 标准声明以字段为准，禁止 Extra 覆盖
		}
		m[k] = v
	}
	return json.Marshal(m)
}

// UnmarshalJSON 接受 NumericDate 数字与旧版 RFC3339 字符串，aud 接受字符串/数组；
// 未知声明收集到 Extra（标准声明不放 Extra）。
func (c *Claims) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if b := raw["sub"]; len(b) > 0 && string(b) != "null" {
		if err := json.Unmarshal(b, &c.Subject); err != nil {
			return err
		}
	}
	if b := raw["jti"]; len(b) > 0 && string(b) != "null" {
		if err := json.Unmarshal(b, &c.ID); err != nil {
			return err
		}
	}
	c.Audience = ""
	c.audiences = nil
	var err error
	if c.ExpiresAt, err = parseDateClaim(raw["exp"]); err != nil {
		return err
	}
	if c.IssuedAt, err = parseDateClaim(raw["iat"]); err != nil {
		return err
	}
	if c.NotBefore, err = parseDateClaim(raw["nbf"]); err != nil {
		return err
	}
	if b := raw["aud"]; len(b) > 0 && string(b) != "null" {
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			c.Audience = s
			c.audiences = []string{s}
		} else {
			var list []string
			if err := json.Unmarshal(b, &list); err != nil {
				return err
			}
			c.audiences = list
			if len(list) > 0 {
				c.Audience = list[0]
			}
		}
	}
	c.Extra = nil
	for k, b := range raw {
		switch k {
		case "sub", "exp", "iat", "nbf", "aud", "jti":
			continue
		}
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		if c.Extra == nil {
			c.Extra = map[string]any{}
		}
		c.Extra[k] = v
	}
	return nil
}

// parseDateClaim 解析 NumericDate（秒数字）或旧版 RFC3339 字符串。
func parseDateClaim(raw json.RawMessage) (time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return time.Time{}, err
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.UTC(), nil
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.UTC(), nil
		}
		// 兼容字符串形式的 Unix 秒（整串严格解析，拒绝 "123abc" 之类尾随字符）
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			if n <= 0 {
				return time.Time{}, nil
			}
			return time.Unix(n, 0).UTC(), nil
		}
		return time.Time{}, errs.NewError("invalid_argument", fmt.Sprintf("auth: 非法日期声明 %q", s))
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return time.Time{}, err
	}
	if f <= 0 {
		return time.Time{}, nil
	}
	return time.Unix(int64(f), 0).UTC(), nil
}

func (c *Claims) hasAudience(aud string) bool {
	if c.Audience == aud {
		return true
	}
	for _, a := range c.audiences {
		if a == aud {
			return true
		}
	}
	return false
}

// TokenIssuer JWT 签发/校验器。
type TokenIssuer struct {
	alg         JWTAlg
	secret      []byte          // HS256
	rsaKey      *rsa.PrivateKey // RS256
	rsaPub      *rsa.PublicKey
	audience    string
	leeway      time.Duration             // 时钟偏差容忍（默认 30s；负数选项可禁用）
	maxTokenLen int                       // token 最大长度（默认 16KB）
	keyID       string                    // 签发 header kid
	verifyKeys  map[string]*rsa.PublicKey // 可选 kid → 验签公钥环
	revoked     func(jti string) bool     // 可选 jti 吊销检查
}

// TokenOption 签发/校验器选项（v1.7.3 S-02，ADR-028）。
type TokenOption func(*TokenIssuer)

// WithTokenLeeway 时钟偏差容忍；d < 0 表示禁用容忍（要求严格时间）。
func WithTokenLeeway(d time.Duration) TokenOption {
	return func(t *TokenIssuer) {
		if d < 0 {
			t.leeway = 0
			return
		}
		t.leeway = d
	}
}

// WithMaxTokenLength token 最大字节数（n>0 生效，默认 16KB）。
func WithMaxTokenLength(n int) TokenOption {
	return func(t *TokenIssuer) {
		if n > 0 {
			t.maxTokenLen = n
		}
	}
}

// WithKeyID 签发时在 header 写入 kid（密钥轮换标识）。
func WithKeyID(kid string) TokenOption { return func(t *TokenIssuer) { t.keyID = kid } }

// WithVerificationKey 注册 kid 对应的 RS256 验签公钥（支持多钥轮换）。
func WithVerificationKey(kid string, pub *rsa.PublicKey) TokenOption {
	return func(t *TokenIssuer) {
		if t.verifyKeys == nil {
			t.verifyKeys = map[string]*rsa.PublicKey{}
		}
		t.verifyKeys[kid] = pub
	}
}

// WithRevocationCheck 注册 jti 吊销检查（返回 true 表示已吊销）。
func WithRevocationCheck(fn func(jti string) bool) TokenOption {
	return func(t *TokenIssuer) { t.revoked = fn }
}

func (t *TokenIssuer) defaults() {
	t.leeway = 30 * time.Second
	t.maxTokenLen = 16 << 10
}

// MinRSAKeyBits RS256 私钥/公钥最小位数（S-02）。
const MinRSAKeyBits = 2048

// MinSecretLen HS256 密钥最小长度（S07：密钥最小长度校验）。
const MinSecretLen = 32

// NewHS256 构造 HMAC 签发器；密钥 MUST ≥32 字节（S07）。
func NewHS256(secret []byte, audience string) (*TokenIssuer, error) {
	return NewHS256WithOptions(secret, audience)
}

// NewHS256WithOptions 构造 HS256 签发器并应用选项（v1.7.3）。
func NewHS256WithOptions(secret []byte, audience string, opts ...TokenOption) (*TokenIssuer, error) {
	if len(secret) < MinSecretLen {
		return nil, errs.NewError("internal_error",
			fmt.Sprintf("auth: HS256 密钥必须 ≥%d 字节，实际 %d", MinSecretLen, len(secret)))
	}
	secretCopy := bytes.Clone(secret)
	t := &TokenIssuer{alg: HS256, secret: secretCopy, audience: audience}
	t.defaults()
	for _, f := range opts {
		f(t)
	}
	return t, nil
}

// NewRS256 构造 RSA 签发器；私钥位数必须 ≥2048（v1.7.3 S-02）。
func NewRS256(key *rsa.PrivateKey, audience string) (*TokenIssuer, error) {
	return NewRS256WithOptions(key, audience)
}

// NewRS256WithOptions 构造 RS256 签发器并应用选项（v1.7.3）。
func NewRS256WithOptions(key *rsa.PrivateKey, audience string, opts ...TokenOption) (*TokenIssuer, error) {
	if key == nil || key.N == nil {
		return nil, errs.NewError("internal_error", "auth: RS256 私钥不能为空")
	}
	if key.N.BitLen() < MinRSAKeyBits {
		return nil, errs.NewError("internal_error",
			fmt.Sprintf("auth: RS256 私钥位数必须 ≥%d，实际 %d", MinRSAKeyBits, key.N.BitLen()))
	}
	t := &TokenIssuer{alg: RS256, rsaKey: key, rsaPub: &key.PublicKey, audience: audience}
	t.defaults()
	for _, f := range opts {
		f(t)
	}
	for kid, pub := range t.verifyKeys {
		if pub == nil || pub.N == nil || pub.N.BitLen() < MinRSAKeyBits {
			return nil, errs.NewError("internal_error",
				fmt.Sprintf("auth: 验签公钥 %q 位数必须 ≥%d", kid, MinRSAKeyBits))
		}
	}
	return t, nil
}

// Issue 签发 Token：exp 必填（S07）。
func (t *TokenIssuer) Issue(sub string, ttl time.Duration) (string, error) {
	return t.IssueWithClaims(Claims{Subject: sub}, ttl)
}

// IssueWithClaims 按自定义声明签发 Token（v1.7.3）：ttl>0 必填，exp 由 ttl 决定；
// nbf/jti/Extra 透传；未指定 audience 时使用签发器默认 audience。
func (t *TokenIssuer) IssueWithClaims(base Claims, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errs.NewError("invalid_argument", "auth: TTL 必须 > 0")
	}
	now := time.Now()
	c := base
	c.ExpiresAt = now.Add(ttl)
	if c.IssuedAt.IsZero() {
		c.IssuedAt = now
	}
	if c.Audience == "" && len(c.audiences) == 0 && t.audience != "" {
		c.Audience = t.audience
	}
	header := map[string]string{"alg": string(t.alg), "typ": "JWT"}
	if t.keyID != "" {
		header["kid"] = t.keyID
	}
	return t.encode(header, c)
}

func (t *TokenIssuer) encode(header map[string]string, c Claims) (string, error) {
	hb, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64URL(hb) + "." + base64URL(cb)
	sig, err := t.sign([]byte(payload))
	if err != nil {
		return "", err
	}
	return payload + "." + base64URL(sig), nil
}

func (t *TokenIssuer) sign(payload []byte) ([]byte, error) {
	switch t.alg {
	case HS256:
		mac := hmac.New(sha256.New, t.secret)
		mac.Write(payload)
		return mac.Sum(nil), nil
	case RS256:
		digest := sha256.Sum256(payload)
		return rsaSign(t.rsaKey, digest[:])
	}
	return nil, errs.NewError("internal_error", "auth: 不支持的算法")
}

// Parse 校验并解析 Token（S07）：
// alg 必须与配置一致（none/算法混用即拒绝——防 alg 混淆）；
// exp 必须存在且未过期（容忍 leeway 内偏差）；nbf 不得晚于当前+leeway；
// aud 配置了就必须匹配；kid 在配置密钥环时用于选择验签公钥；jti 可经吊销回调拒绝。
func (t *TokenIssuer) Parse(token string) (*Claims, error) {
	if len(token) == 0 || len(token) > t.maxTokenLen {
		return nil, unauth("token 长度非法")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, unauth("token 格式非法")
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}
	hb, err := base64Decode(parts[0])
	if err != nil {
		return nil, unauth("token header 非法")
	}
	if err := json.Unmarshal(hb, &header); err != nil {
		return nil, unauth("token header 非法")
	}
	// S07 alg 混淆防护：header.alg 必须等于配置算法，缺省即拒绝
	if JWTAlg(header.Alg) != t.alg {
		return nil, unauth("算法不在白名单")
	}
	var verifyPub *rsa.PublicKey
	if t.alg == RS256 {
		verifyPub = t.rsaPub
		if header.Kid != "" {
			pub, ok := t.verifyKeys[header.Kid]
			if !ok || pub == nil {
				return nil, unauth("未知密钥标识 kid")
			}
			verifyPub = pub
		}
	}
	sig, err := base64Decode(parts[2])
	if err != nil {
		return nil, unauth("token 签名非法")
	}
	payload := parts[0] + "." + parts[1]
	if err := t.verify([]byte(payload), sig, verifyPub); err != nil {
		return nil, err
	}
	cb, err := base64Decode(parts[1])
	if err != nil {
		return nil, unauth("token payload 非法")
	}
	var c Claims
	if err := json.Unmarshal(cb, &c); err != nil {
		return nil, unauth("token payload 非法")
	}
	now := time.Now()
	if c.ExpiresAt.IsZero() || now.After(c.ExpiresAt.Add(t.leeway)) {
		return nil, unauth("token 已过期")
	}
	if !c.NotBefore.IsZero() && now.Add(t.leeway).Before(c.NotBefore) {
		return nil, unauth("token 尚未生效")
	}
	if t.revoked != nil && c.ID != "" && t.revoked(c.ID) {
		return nil, unauth("token 已吊销")
	}
	if t.audience != "" && !c.hasAudience(t.audience) {
		return nil, unauth("audience 不匹配")
	}
	return &c, nil
}

func (t *TokenIssuer) verify(payload, sig []byte, pub *rsa.PublicKey) error {
	switch t.alg {
	case HS256:
		mac := hmac.New(sha256.New, t.secret)
		mac.Write(payload)
		want := mac.Sum(nil)
		if !hmac.Equal(sig, want) { // hmac.Equal 为恒定时间比较
			return unauth("签名校验失败")
		}
		return nil
	case RS256:
		digest := sha256.Sum256(payload)
		if pub == nil || !rsaVerify(pub, digest[:], sig) {
			return unauth("签名校验失败")
		}
		return nil
	}
	return unauth("不支持的算法")
}

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func base64Decode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

// unauth 统一 401 构造：Parse/校验失败的业务码 unauthorized + HTTP 401
// （修复：NewError 默认 Status=500，未显式 WithStatus 的疏漏）。
func unauth(msg string) *errs.Error {
	return errs.NewError("unauthorized", msg, errs.WithStatus(401))
}
