package mfa

import (
	"strconv"
	"testing"
	"time"
)

func TestReviewCSPAttemptLimiterLockoutAndReset(t *testing.T) {
	if _, err := NewAttemptLimiter(0, time.Minute, time.Minute); err == nil {
		t.Fatal("非法参数应返回 invalid_argument")
	}
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	limiter, err := NewAttemptLimiter(3, time.Minute, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	limiter.now = func() time.Time { return now }
	cfg := Config{Strict: true, Skew: 0}

	code, err := TOTP(secret, now, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// 2 次失败后成功应清零失败计数
	if limiter.Validate("acct", secret, "000000", now, cfg) {
		t.Fatal("错误验证码应失败")
	}
	if limiter.Validate("acct", secret, "000000", now, cfg) {
		t.Fatal("错误验证码应失败")
	}
	if !limiter.Validate("acct", secret, code, now, cfg) {
		t.Fatal("未达阈值的正确验证码应通过")
	}
	if limiter.Validate("acct", secret, "000000", now, cfg) {
		t.Fatal("错误验证码应失败")
	}
	if limiter.Validate("acct", secret, "000000", now, cfg) {
		t.Fatal("错误验证码应失败")
	}
	if !limiter.Validate("acct", secret, code, now, cfg) {
		t.Fatal("成功验证后计数应已重置，仍可再失败 2 次")
	}

	// 连续 3 次失败触发锁定，锁定期内正确验证码也拒绝
	for i := 0; i < 3; i++ {
		if limiter.Validate("acct", secret, "000000", now, cfg) {
			t.Fatal("错误验证码应失败")
		}
	}
	if limiter.Validate("acct", secret, code, now, cfg) {
		t.Fatal("锁定期内正确验证码应拒绝")
	}
	if limiter.Allow("acct") {
		t.Fatal("锁定期内 Allow 应返回 false")
	}
	// 其他 key 不受影响
	if !limiter.Validate("other", secret, code, now, cfg) {
		t.Fatal("其他 key 不应受锁定影响")
	}
	// 锁定到期后恢复
	now = now.Add(5*time.Minute + time.Second)
	if !limiter.Allow("acct") {
		t.Fatal("锁定到期后应恢复")
	}
	code2, err := TOTP(secret, now, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !limiter.Validate("acct", secret, code2, now, cfg) {
		t.Fatal("锁定到期后正确验证码应通过")
	}
}

func TestReviewCSPAttemptLimiterBounded(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	l, err := NewAttemptLimiter(1, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	l.now = func() time.Time { return now }
	cfg := Config{Strict: true, Skew: 0}
	for i := 0; i < maxAttemptLimiterEntries+100; i++ {
		key := "k-" + strconv.Itoa(i)
		l.Validate(key, secret, "000000", now, cfg)
		if len(l.entries) > maxAttemptLimiterEntries {
			t.Fatalf("AttemptLimiter 条目超上限: %d", len(l.entries))
		}
	}
}
