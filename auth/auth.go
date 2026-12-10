// Package auth 提供认证与授权（S07/总纲 §10）：
// JWT 仅 HS256/RS256 白名单（alg 混淆拒绝、exp 必校验、aud 可选、密钥最小长度）；
// Cookie + Session 为 Web 默认，JWT 仅用于 API Token/移动端；
// 授权 v1 只有 Policy：auth.Can(ctx, "user.update") + RequirePermission 中间件。
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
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

// CanFunc 自定义策略钩子（默认内置集合判定）。
var canFunc = defaultCan

// SetCanFunc 注入自定义策略（bootstrap 启动期调用一次）。
func SetCanFunc(fn func(ctx context.Context, action string) bool) { canFunc = fn }

// Can 授权判定（总纲 §10）：默认按 Permissions 集合（含 "*" 通配）；
// 项目可经 SetCanFunc 自定义策略。
func Can(ctx context.Context, action string) bool {
	return canFunc(ctx, action)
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
type Claims struct {
	Subject   string    `json:"sub"`
	ExpiresAt time.Time `json:"exp"`
	IssuedAt  time.Time `json:"iat"`
	Audience  string    `json:"aud,omitempty"`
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
	return &TokenIssuer{alg: HS256, secret: secret, audience: audience}, nil
}

// NewRS256 构造 RSA 签发器。
func NewRS256(key *rsa.PrivateKey, audience string) (*TokenIssuer, error) {
	if key == nil || key.PublicKey.N == nil {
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
		return nil, errs.NewError("unauthorized", "token 格式非法")
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	hb, err := base64Decode(parts[0])
	if err != nil {
		return nil, errs.NewError("unauthorized", "token header 非法")
	}
	if err := json.Unmarshal(hb, &header); err != nil {
		return nil, errs.NewError("unauthorized", "token header 非法")
	}
	// S07 alg 混淆防护：header.alg 必须等于配置算法，缺省即拒绝
	if JWTAlg(header.Alg) != t.alg {
		return nil, errs.NewError("unauthorized", "算法不在白名单")
	}
	sig, err := base64Decode(parts[2])
	if err != nil {
		return nil, errs.NewError("unauthorized", "token 签名非法")
	}
	payload := parts[0] + "." + parts[1]
	if err := t.verify([]byte(payload), sig); err != nil {
		return nil, err
	}
	cb, err := base64Decode(parts[1])
	if err != nil {
		return nil, errs.NewError("unauthorized", "token payload 非法")
	}
	var c Claims
	if err := json.Unmarshal(cb, &c); err != nil {
		return nil, errs.NewError("unauthorized", "token payload 非法")
	}
	if c.ExpiresAt.IsZero() || time.Now().After(c.ExpiresAt) {
		return nil, errs.NewError("unauthorized", "token 已过期")
	}
	if t.audience != "" && c.Audience != t.audience {
		return nil, errs.NewError("unauthorized", "audience 不匹配")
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
			return errs.NewError("unauthorized", "签名校验失败")
		}
		return nil
	case RS256:
		digest := sha256.Sum256(payload)
		if !rsaVerify(t.rsaPub, digest[:], sig) {
			return errs.NewError("unauthorized", "签名校验失败")
		}
		return nil
	}
	return errs.NewError("unauthorized", "不支持的算法")
}

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func base64Decode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}
