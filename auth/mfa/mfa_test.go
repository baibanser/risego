package mfa_test

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth/mfa"
)

var rfcSecret = func() string {
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	return enc.EncodeToString([]byte("12345678901234567890"))
}()

// RFC 6238 附录 B SHA1 测试向量（8 位）。
func TestRFC6238Vectors(t *testing.T) {
	cases := []struct {
		unix int64
		want string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
	}
	cfg := mfa.Config{Period: 30 * time.Second, Digits: 8, Skew: 0}
	for _, tc := range cases {
		got, err := mfa.TOTP(rfcSecret, time.Unix(tc.unix, 0).UTC(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("t=%d got=%s want=%s", tc.unix, got, tc.want)
		}
	}
}

func TestValidateWindowAndReplay(t *testing.T) {
	cfg := mfa.Config{Period: 30 * time.Second, Digits: 6, Skew: 1}
	at := time.Unix(59, 0).UTC()
	code, err := mfa.TOTP(rfcSecret, at, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !mfa.Validate(rfcSecret, code, at, cfg) {
		t.Fatal("当前时间窗应通过")
	}
	if !mfa.Validate(rfcSecret, code, at.Add(30*time.Second), cfg) {
		t.Fatal("±1 步时间窗应通过")
	}
	if mfa.Validate(rfcSecret, code, at.Add(90*time.Second), cfg) {
		t.Fatal("超出时间窗应拒绝")
	}
	if mfa.Validate(rfcSecret, "000000", at, cfg) {
		t.Fatal("错误验证码应拒绝")
	}
	guard := mfa.NewMemoryReplayGuard()
	if !mfa.Validate(rfcSecret, code, at, cfg, guard) {
		t.Fatal("首次验证应通过")
	}
	if mfa.Validate(rfcSecret, code, at, cfg, guard) {
		t.Fatal("同一时间步重放应拒绝")
	}
	// v1.7.9：Strict 允许显式 Skew=0，严格只接受当前时间步。
	strict := mfa.Config{Period: 30 * time.Second, Digits: 6, Skew: 0, Strict: true}
	if !mfa.Validate(rfcSecret, code, at, strict) {
		t.Fatal("Strict 当前时间步应通过")
	}
	if mfa.Validate(rfcSecret, code, at.Add(30*time.Second), strict) {
		t.Fatal("Strict 相邻时间步应拒绝")
	}
}

func TestGenerateSecretAndProvisioningURI(t *testing.T) {
	secret, err := mfa.GenerateSecret()
	if err != nil || len(secret) != 32 {
		t.Fatalf("GenerateSecret: %q %v", secret, err)
	}
	uri := mfa.ProvisioningURI("RiseGo", "alice@example.com", secret, mfa.Config{})
	for _, want := range []string{"otpauth://totp/", "secret=" + secret, "issuer=RiseGo", "digits=6", "period=30", "algorithm=SHA1"} {
		if !strings.Contains(uri, want) {
			t.Fatalf("URI 缺少 %q: %s", want, uri)
		}
	}
	if _, err := mfa.HOTP("!!!invalid!!!", 1, 6); err == nil {
		t.Fatal("非法 Base32 密钥应报错")
	}
}
