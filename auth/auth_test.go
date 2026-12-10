package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/auth"
	"github.com/baibanser/risego/errs"
)

func b64Encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func hs256(t *testing.T) *auth.TokenIssuer {
	t.Helper()
	issuer, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "risego-api")
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}

// S07：HS256 签发/校验往返。
func TestJWT_HS256RoundTrip(t *testing.T) {
	issuer := hs256(t)
	token, err := issuer.Issue("100", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c, err := issuer.Parse(token)
	if err != nil || c.Subject != "100" || c.Audience != "risego-api" {
		t.Fatalf("解析失败: %v %+v", err, c)
	}
}

// S07：alg 混淆拒绝——token 头 alg 与配置算法不一致一律拒绝。
func TestJWT_AlgConfusionRejected(t *testing.T) {
	rsaIssuer := mustRS256(t)
	rsToken, _ := rsaIssuer.Issue("100", time.Hour)

	// RS256 签发的 token 拿到 HS256 校验器 → 拒绝（典型 alg 混淆：RS 公钥当 HMAC 密钥）
	if _, err := hs256(t).Parse(rsToken); err == nil {
		t.Fatal("S07: RS256 token 对 HS256 校验器必须拒绝")
	}
	// alg=none 改写
	token, _ := hs256(t).Issue("100", time.Hour)
	parts := strings.Split(token, ".")
	noneHeader := base64URLOf(`{"alg":"none","typ":"JWT"}`)
	forged := noneHeader + "." + parts[1] + "."
	if _, err := hs256(t).Parse(forged); err == nil {
		t.Fatal("S07: alg=none 必须拒绝")
	}
	// 签发器算法被 token 声明为小写变体 → 拒绝
	upperHeader := base64URLOf(`{"alg":"hs256","typ":"JWT"}`)
	forged2 := upperHeader + "." + parts[1] + "." + parts[2]
	if _, err := hs256(t).Parse(forged2); err == nil {
		t.Fatal("S07: 算法名大小写变体必须拒绝")
	}
}

func base64URLOf(s string) string {
	return b64Encode([]byte(s))
}

// S07：exp 必须存在且未过期；aud 可选但配置后必须匹配。
func TestJWT_ExpAndAud(t *testing.T) {
	issuer := hs256(t)
	// 过期 token
	expired, _ := issuer.Issue("100", -time.Hour)
	if _, err := issuer.Parse(expired); err == nil {
		t.Fatal("S07: 过期 token 必须拒绝")
	}
	// aud 不匹配
	other, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), "other-aud")
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := other.Issue("100", time.Hour)
	if _, err := issuer.Parse(tok); err == nil {
		t.Fatal("S07: audience 不匹配必须拒绝")
	}
}

// S07：密钥最小长度。
func TestJWT_SecretMinLength(t *testing.T) {
	if _, err := auth.NewHS256([]byte("short-secret"), ""); err == nil {
		t.Fatal("S07: <32 字节密钥必须拒绝")
	}
	if _, err := auth.NewHS256([]byte(strings.Repeat("k", 32)), ""); err != nil {
		t.Fatal("32 字节密钥应通过")
	}
}

// S07：RS256 往返。
func TestJWT_RS256RoundTrip(t *testing.T) {
	issuer := mustRS256(t)
	token, err := issuer.Issue("42", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c, err := issuer.Parse(token)
	if err != nil || c.Subject != "42" {
		t.Fatalf("RS256 往返失败: %v", err)
	}
	// 篡改 payload
	parts := strings.Split(token, ".")
	tampered := parts[0] + "." + b64Encode([]byte(`{"sub":"999","exp":4102444800}`)) + "." + parts[2]
	if _, err := issuer.Parse(tampered); err == nil {
		t.Fatal("篡改 payload 必须拒绝")
	}
}

func mustRS256(t *testing.T) *auth.TokenIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewRS256(key, "risego-api")
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}

// 授权：Can/Policy/通配。
func TestPolicyCan(t *testing.T) {
	ctx := context.Background()
	if auth.Can(ctx, "user.update") {
		t.Fatal("无主体必须拒绝")
	}
	p := &auth.Principal{ID: 1, Permissions: []string{"user.read", "user.update"}}
	ctx2 := auth.WithUser(ctx, p)
	if !auth.Can(ctx2, "user.update") || !auth.Can(ctx2, "user.read") {
		t.Fatal("已有权限应放行")
	}
	if auth.Can(ctx2, "user.delete") {
		t.Fatal("未授权动作必须拒绝")
	}
	wild := &auth.Principal{ID: 2, Permissions: []string{"*"}}
	if !auth.Can(auth.WithUser(ctx, wild), "anything") {
		t.Fatal("通配应放行")
	}
	// 自定义策略
	auth.SetCanFunc(func(ctx context.Context, action string) bool {
		return action == "always.allow"
	})
	if !auth.Can(ctx, "always.allow") || auth.Can(ctx2, "user.update") {
		t.Fatal("自定义策略应生效")
	}
	auth.SetCanFunc(nil) // 恢复默认
}

// 403 映射：RequirePermission 语义由 middleware 包 e2e 覆盖，此处验证错误值。
func TestForbiddenSentinel(t *testing.T) {
	if errs.ErrForbidden.Status != 403 {
		t.Fatal("forbidden 应映射 403")
	}
}
