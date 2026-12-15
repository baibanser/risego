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
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/errs"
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
// auth.Policy（v1.7.0，ADR-025）；本函数保留至主版本移除，内部以读写锁保证并发安全。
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
// Deprecated: 新代码优先使用 middleware.RequirePermissionWithPolicy 注入实例级策略。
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
type Claims struct {
	Subject   string    `json:"sub"`
	ExpiresAt time.Time `json:"exp"`
	IssuedAt  time.Time `json:"iat"`
	Audience  string    `json:"aud,omitempty"`

	audiences []string // 解析得到的受众列表（字符串或数组）
}

type claimsWire struct {
	Subject   string `json:"sub"`
	ExpiresAt int64  `json:"exp"`
	IssuedAt  int64  `json:"iat,omitempty"`
	Audience  any    `json:"aud,omitempty"`
}

// MarshalJSON 以 NumericDate 输出 exp/iat。
func (c Claims) MarshalJSON() ([]byte, error) {
	w := claimsWire{Subject: c.Subject, ExpiresAt: c.ExpiresAt.Unix()}
	if !c.IssuedAt.IsZero() {
		w.IssuedAt = c.IssuedAt.Unix()
	}
	if len(c.audiences) > 0 {
		w.Audience = c.audiences
	} else if c.Audience != "" {
		w.Audience = c.Audience
	}
	return json.Marshal(w)
}

// UnmarshalJSON 接受 NumericDate 数字与旧版 RFC3339 字符串，aud 接受字符串/数组。
func (c *Claims) UnmarshalJSON(data []byte) error {
	var raw struct {
		Subject   string          `json:"sub"`
		ExpiresAt json.RawMessage `json:"exp"`
		IssuedAt  json.RawMessage `json:"iat"`
		Audience  json.RawMessage `json:"aud"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Subject = raw.Subject
	c.Audience = ""
	c.audiences = nil
	var err error
	if c.ExpiresAt, err = parseDateClaim(raw.ExpiresAt); err != nil {
		return err
	}
	if c.IssuedAt, err = parseDateClaim(raw.IssuedAt); err != nil {
		return err
	}
	if len(raw.Audience) > 0 && string(raw.Audience) != "null" {
		var s string
		if err := json.Unmarshal(raw.Audience, &s); err == nil {
			c.Audience = s
			c.audiences = []string{s}
		} else {
			var list []string
			if err := json.Unmarshal(raw.Audience, &list); err != nil {
				return err
			}
			c.audiences = list
			if len(list) > 0 {
				c.Audience = list[0]
			}
		}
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
		// 兼容字符串形式的 Unix 秒
		var n int64
		if _, err := fmt.Sscan(s, &n); err == nil {
			if n <= 0 {
				return time.Time{}, nil
			}
			return time.Unix(n, 0).UTC(), nil
		}
		return time.Time{}, fmt.Errorf("auth: 非法日期声明 %q", s)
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
	alg      JWTAlg
	secret   []byte          // HS256
	rsaKey   *rsa.PrivateKey // RS256
	rsaPub   *rsa.PublicKey
	audience string
}

// MinSecretLen HS256 密钥最小长度（S07：密钥最小长度校验）。
const MinSecretLen = 32

// NewHS256 构造 HMAC 签发器；密钥 MUST ≥32 字节（S07）。
func NewHS256(secret []byte, audience string) (*TokenIssuer, error) {
	if len(secret) < MinSecretLen {
		return nil, errs.NewError("internal_error",
			fmt.Sprintf("auth: HS256 密钥必须 ≥%d 字节，实际 %d", MinSecretLen, len(secret)))
	}
	secretCopy := bytes.Clone(secret)
	return &TokenIssuer{alg: HS256, secret: secretCopy, audience: audience}, nil
}

// NewRS256 构造 RSA 签发器。
func NewRS256(key *rsa.PrivateKey, audience string) (*TokenIssuer, error) {
	if key == nil || key.N == nil {
		return nil, errs.NewError("internal_error", "auth: RS256 私钥不能为空")
	}
	return &TokenIssuer{alg: RS256, rsaKey: key, rsaPub: &key.PublicKey, audience: audience}, nil
}

// Issue 签发 Token：exp 必填（S07）。
func (t *TokenIssuer) Issue(sub string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", errs.NewError("invalid_argument", "auth: TTL 必须 > 0")
	}
	now := time.Now()
	c := Claims{Subject: sub, ExpiresAt: now.Add(ttl), IssuedAt: now, Audience: t.audience}
	header := map[string]string{"alg": string(t.alg), "typ": "JWT"}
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
// exp 必须存在且未过期；aud 配置了就必须匹配。
func (t *TokenIssuer) Parse(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, unauth("token 格式非法")
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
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
	sig, err := base64Decode(parts[2])
	if err != nil {
		return nil, unauth("token 签名非法")
	}
	payload := parts[0] + "." + parts[1]
	if err := t.verify([]byte(payload), sig); err != nil {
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
	if c.ExpiresAt.IsZero() || time.Now().After(c.ExpiresAt) {
		return nil, unauth("token 已过期")
	}
	if t.audience != "" && !c.hasAudience(t.audience) {
		return nil, unauth("audience 不匹配")
	}
	return &c, nil
}

func (t *TokenIssuer) verify(payload, sig []byte) error {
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
		if !rsaVerify(t.rsaPub, digest[:], sig) {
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
