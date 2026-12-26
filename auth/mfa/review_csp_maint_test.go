package mfa_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/auth/mfa"
)

type captureGuard struct {
	key string
	ttl time.Duration
}

func (g *captureGuard) Allow(key string, ttl time.Duration) bool {
	g.key = key
	g.ttl = ttl
	return true
}

// SEC-03/SEC-04：ReplayGuard key 不含明文密钥，TTL 覆盖 counter 完整 Skew 窗口（ADR-103）。
func TestReviewCSPReplayKeyHashedAndTTLCoversWindow(t *testing.T) {
	secret, err := mfa.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	cfg := mfa.Config{Period: time.Second, Skew: 2, Strict: true}
	at := time.Unix(1_700_000_000, 0).UTC()
	code, err := mfa.TOTP(secret, at, cfg)
	if err != nil {
		t.Fatal(err)
	}
	g := &captureGuard{}
	if !mfa.Validate(secret, code, at, cfg, g) {
		t.Fatal("首次验证应通过")
	}
	if strings.Contains(g.key, secret) {
		t.Fatalf("ReplayGuard key 含明文 secret: %q", g.key)
	}
	if len(g.key) != 64 {
		t.Fatalf("ReplayGuard key 应为 64 位 hex SHA-256 摘要，实际 len=%d key=%q", len(g.key), g.key)
	}
	// at 位于 counter 窗口起点：Skew=2 时窗口总宽 5*Period=5s，截止时间距 at 为 3s。
	if g.ttl < 3*time.Second {
		t.Fatalf("重放 TTL 应覆盖 counter 剩余合法窗口（>=3s），实际 %v", g.ttl)
	}
}

// COR-04：亚秒/非整秒 Period 返回 invalid_argument 而非除零 panic；Validate 返回 false。
func TestReviewCSPTOTPInvalidPeriod(t *testing.T) {
	secret, err := mfa.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} {
		cfg := mfa.Config{Period: p}
		if _, err := mfa.TOTP(secret, time.Now(), cfg); err == nil {
			t.Fatalf("Period=%v 应返回 invalid_argument", p)
		}
		if mfa.Validate(secret, "123456", time.Now(), cfg) {
			t.Fatalf("Period=%v Validate 应返回 false", p)
		}
		// ProvisioningURI 不得 panic/产生 period=0
		uri := mfa.ProvisioningURI("RiseGo", "alice", secret, cfg)
		if strings.Contains(uri, "period=0&") || strings.HasSuffix(uri, "period=0") {
			t.Fatalf("非法 Period 的 ProvisioningURI 含 period=0: %s", uri)
		}
	}
}
