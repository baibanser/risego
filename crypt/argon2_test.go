package crypt_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/crypt"
)

// S06：Argon2id 哈希/校验，仅接受 argon2id。
func TestArgon2idHashVerify(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	hash, err := h.Hash("correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=") {
		t.Fatalf("应为 argon2id PHC 格式: %q", hash)
	}
	ok, err := h.Verify(hash, "correct-horse")
	if err != nil || !ok {
		t.Fatalf("正确密码应通过: %v %v", ok, err)
	}
	ok, err = h.Verify(hash, "wrong")
	if err != nil || ok {
		t.Fatalf("错误密码应拒绝: %v %v", ok, err)
	}
	// 每次哈希盐不同
	hash2, _ := h.Hash("correct-horse")
	if hash2 == hash {
		t.Fatal("两次哈希应不同（随机盐）")
	}
}

// S06：MD5/SHA1/bcrypt 等弱哈希粘贴即拒绝，不做任何算法回退。
func TestWeakHashFormatsRejected(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	for _, bad := range []string{
		"5f4dcc3b5aa765d61d8327deb882cf99",                                  // MD5
		"356a192b7913b04c54574d18c28d46e639542813",                          // SHA1
		"$2y$12$abcdefghijklmnopqrstuv012345678901234567890123456789012345", // bcrypt
		"$argon2i$v=19$m=1024,t=1,p=1$abc$def",                              // argon2i（仅 argon2id）
		"",                                                                  // 空
	} {
		if _, err := h.Verify(bad, "x"); err == nil {
			t.Fatalf("弱格式 %q 必须报错拒绝（S06）", bad)
		}
	}
}

// S08：登录路径恒定时间——「用户不存在」与「密码错误」路径耗时一致（容差）。
func TestConstantTimeLoginPath(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	hash, _ := h.Hash("some-password")

	const runs = 30
	timeUserMissing := benchVerify(h, "", runs)     // 用户不存在 → dummy 校验
	timeWrongPassword := benchVerify(h, hash, runs) // 用户存在密码错误

	// 两条路径都应执行完整 Argon2 计算（TestParams 下约 0.2ms+），
	// 比值容差 3x（CI 共享环境噪声容忍）。
	if timeUserMissing < 100*time.Microsecond || timeWrongPassword < 100*time.Microsecond {
		t.Fatalf("两条路径均应执行完整校验: missing=%v wrong=%v", timeUserMissing, timeWrongPassword)
	}
	ratio := float64(timeUserMissing) / float64(timeWrongPassword)
	if ratio > 3 || ratio < 1.0/3.0 {
		t.Fatalf("S08: 计时路径差异过大 missing=%v wrong=%v ratio=%.2f", timeUserMissing, timeWrongPassword, ratio)
	}
}

func benchVerify(h *crypt.Hasher, hash string, runs int) time.Duration {
	start := time.Now()
	for i := 0; i < runs; i++ {
		h.VerifyOrDummy(hash, "guess-password")
	}
	return time.Since(start) / time.Duration(runs)
}

// S08：dummy 路径永不成功。
func TestDummyNeverSucceeds(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	if h.VerifyOrDummy("", "risego-dummy-user-not-exists") {
		t.Fatal("dummy 路径不得认证成功")
	}
	if h.VerifyOrDummy("", "") {
		t.Fatal("dummy 路径不得认证成功")
	}
}
