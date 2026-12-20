package auth_test

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
)

func signHS256ForTest(secret []byte, payload string) string {
	header := b64Encode([]byte(`{"alg":"HS256","typ":"JWT"}`))
	p := b64Encode([]byte(payload))
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(header + "." + p))
	return header + "." + p + "." + b64Encode(mac.Sum(nil))
}

// S-02：nbf 未来拒绝；leeway 可容忍边界偏差；过期超过 leeway 拒绝。
func TestJWTNotBeforeAndLeeway(t *testing.T) {
	issuer := hs256(t)
	future := time.Now().Add(2 * time.Hour)
	tok, err := issuer.IssueWithClaims(auth.Claims{Subject: "1", NotBefore: future}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issuer.Parse(tok); !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("nbf 未到应拒绝: %v", err)
	}
	// 容忍窗口覆盖 nbf 与 exp 偏差
	wide, err := auth.NewHS256WithOptions([]byte(strings.Repeat("k", 32)), "risego-api",
		auth.WithTokenLeeway(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wide.Parse(tok); err != nil {
		t.Fatalf("leeway 内应接受 nbf: %v", err)
	}

	// 过期 10s：默认 30s leeway 接受；严格模式拒绝
	secret := []byte(strings.Repeat("k", 32))
	expiredRecently := signHS256ForTest(secret,
		`{"sub":"1","exp":`+itoa64(time.Now().Add(-10*time.Second).Unix())+`,"iat":`+itoa64(time.Now().Add(-time.Hour).Unix())+`,"aud":"risego-api"}`)
	loose, _ := auth.NewHS256(secret, "risego-api")
	if _, err := loose.Parse(expiredRecently); err != nil {
		t.Fatalf("leeway 内已过期 10s 应容忍: %v", err)
	}
	strict, err := auth.NewHS256WithOptions(secret, "risego-api", auth.WithTokenLeeway(-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strict.Parse(expiredRecently); !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("禁用 leeway 后过期 token 应拒绝: %v", err)
	}
}

func itoa64(n int64) string {
	// 测试辅助：避免额外依赖，直接格式化十进制。
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// S-02：token 最大长度限制。
func TestJWTMaxTokenLength(t *testing.T) {
	issuer, err := auth.NewHS256WithOptions([]byte(strings.Repeat("k", 32)), "risego-api",
		auth.WithMaxTokenLength(40))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := issuer.Issue("100", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) <= 40 {
		t.Fatalf("测试 token 应超过 40 字节: %d", len(tok))
	}
	if _, err := issuer.Parse(tok); !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("超长 token 应拒绝: %v", err)
	}
}

// S-02：RS256 最小密钥位数与 kid 密钥轮换。
func TestJWTRSAKeySizeAndKidRotation(t *testing.T) {
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.NewRS256(small, "aud"); err == nil {
		t.Fatal("1024 位 RSA 密钥应被拒绝")
	}
	smallPubIssuerKey, _ := rsa.GenerateKey(rand.Reader, 1024)
	okKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// 验签公钥过小同样拒绝
	if _, err := auth.NewRS256WithOptions(okKey, "aud",
		auth.WithVerificationKey("old", &smallPubIssuerKey.PublicKey)); err == nil {
		t.Fatal("小于 2048 位的验签公钥应被拒绝")
	}

	key1, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key2, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer1, err := auth.NewRS256WithOptions(key1, "aud", auth.WithKeyID("k1"))
	if err != nil {
		t.Fatal(err)
	}
	tok1, err := issuer1.Issue("1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// 新密钥签发但仍信任旧公钥 k1 → 可验旧 token
	verifier, err := auth.NewRS256WithOptions(key2, "aud",
		auth.WithKeyID("k2"), auth.WithVerificationKey("k1", &key1.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Parse(tok1); err != nil {
		t.Fatalf("kid 轮换旧公钥应验签通过: %v", err)
	}
	// 未注册 kid 的验证器拒绝带未知 kid 的 token
	noRing, err := auth.NewRS256(key2, "aud")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noRing.Parse(tok1); !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("未知 kid 应拒绝: %v", err)
	}
	// 无 kid token 仍可用主密钥验签
	tok2, _ := noRing.Issue("2", time.Hour)
	if _, err := noRing.Parse(tok2); err != nil {
		t.Fatalf("无 kid 兼容路径失败: %v", err)
	}
}

// S-02：jti 吊销回调与自定义声明透传。
func TestJWTRevocationAndExtraClaims(t *testing.T) {
	revoked := map[string]bool{}
	issuer, err := auth.NewHS256WithOptions([]byte(strings.Repeat("k", 32)), "risego-api",
		auth.WithRevocationCheck(func(jti string) bool { return revoked[jti] }))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := issuer.IssueWithClaims(auth.Claims{
		Subject:   "7",
		ID:        "jti-1",
		NotBefore: time.Now().Add(-time.Minute),
		Extra:     map[string]any{"role": "admin", "level": 3},
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c, err := issuer.Parse(tok)
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != "jti-1" || c.Extra["role"] != "admin" || c.NotBefore.IsZero() {
		t.Fatalf("jti/Extra/nbf 未透传: %+v", c)
	}
	revoked["jti-1"] = true
	if _, err := issuer.Parse(tok); !errors.Is(err, errs.ErrUnauthorized) {
		t.Fatalf("已吊销 jti 应拒绝: %v", err)
	}
}
