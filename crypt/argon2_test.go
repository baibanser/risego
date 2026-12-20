package crypt_test

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/crypt"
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

	const runs = 31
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
	// 预热，排除首次调用的初始化与缓存未命中开销。
	for i := 0; i < 3; i++ {
		h.VerifyOrDummy(hash, "guess-password")
	}
	samples := make([]time.Duration, runs)
	for i := range samples {
		start := time.Now()
		h.VerifyOrDummy(hash, "guess-password")
		samples[i] = time.Since(start)
	}
	// 取中位数而非平均值：偶发 GC/调度停顿不应扭曲整条路径的计时。
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return samples[runs/2]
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

// S-02：verify 校验版本与 m/t/p 上限、盐/哈希长度，拒绝外部构造的超大参数。
func TestArgon2VerifyParameterBounds(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	validSalt := "c2FsdHNhbHQ"            // "saltsalt" (8 bytes)
	validHash := "aGFzaGhhc2hoYXNoaGFzaA" // 16 bytes
	bad := []struct {
		name string
		hash string
	}{
		{"bad-version", "$argon2id$v=18$m=1024,t=1,p=1$" + validSalt + "$" + validHash},
		{"memory-too-large", "$argon2id$v=19$m=2000000,t=1,p=1$" + validSalt + "$" + validHash},
		{"time-too-large", "$argon2id$v=19$m=1024,t=11,p=1$" + validSalt + "$" + validHash},
		{"threads-too-large", "$argon2id$v=19$m=1024,t=1,p=17$" + validSalt + "$" + validHash},
		{"memory-zero", "$argon2id$v=19$m=0,t=1,p=1$" + validSalt + "$" + validHash},
		{"salt-too-short", "$argon2id$v=19$m=1024,t=1,p=1$YWJj$" + validHash},
		{"hash-too-short", "$argon2id$v=19$m=1024,t=1,p=1$" + validSalt + "$aGFzaGhhc2g"},
		{"salt-empty", "$argon2id$v=19$m=1024,t=1,p=1$$" + validHash},
	}
	for _, tc := range bad {
		if ok, err := h.Verify(tc.hash, "x"); err == nil || ok {
			t.Fatalf("%s 应返回参数错误且不通过: ok=%v err=%v", tc.name, ok, err)
		}
	}
	// 正常哈希仍可通过
	hash, err := h.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := h.Verify(hash, "pw"); err != nil || !ok {
		t.Fatalf("正常哈希回归失败: %v %v", ok, err)
	}
}

// 回归 B-28：Verify 拒绝低于安全下界的极弱参数哈希；VerifyOrDummy 对非法哈希也返回 false。
func TestArgon2VerifyRejectsWeakParams(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	validSalt := "c2FsdHNhbHQ"
	validHash := "aGFzaGhhc2hoYXNoaGFzaA"
	for _, hash := range []string{
		"$argon2id$v=19$m=1,t=1,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=1023,t=1,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=1024,t=0,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=1024,t=1,p=0$" + validSalt + "$" + validHash,
	} {
		if ok, err := h.Verify(hash, "pw"); err == nil || ok {
			t.Fatalf("极弱参数哈希应被拒绝: hash=%s ok=%v err=%v", hash, ok, err)
		}
	}
	// TestParams 边界（m=1024,t=1,p=1）仍可生成并校验
	hash, err := h.Hash("pw")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := h.Verify(hash, "pw"); err != nil || !ok {
		t.Fatalf("TestParams 哈希应可验证: ok=%v err=%v", ok, err)
	}
	if h.VerifyOrDummy("not-a-phc-hash", "pw") {
		t.Fatal("非法哈希 VerifyOrDummy 应返回 false")
	}
	if h.VerifyOrDummy("$argon2id$v=19$m=1,t=1,p=1$"+validSalt+"$"+validHash, "pw") {
		t.Fatal("极弱参数哈希 VerifyOrDummy 应返回 false")
	}
}

// 回归：PHC 各段解析/解码失败分支均显式拒绝（非法版本/参数/盐/哈希）。
func TestArgon2VerifyMalformedPHC(t *testing.T) {
	h := crypt.NewHasher(crypt.TestParams())
	validSalt := "c2FsdHNhbHQ"
	validHash := "aGFzaGhhc2hoYXNoaGFzaA"
	for _, hash := range []string{
		"$argon2id$badversion$m=1024,t=1,p=1$" + validSalt + "$" + validHash,
		"$argon2id$v=19$badparams$" + validSalt + "$" + validHash,
		"$argon2id$v=19$m=1024,t=1,p=1$!!!$" + validHash,
		"$argon2id$v=19$m=1024,t=1,p=1$" + validSalt + "$!!!",
	} {
		if ok, err := h.Verify(hash, "pw"); err == nil || ok {
			t.Fatalf("畸形 PHC 应拒绝: hash=%s ok=%v err=%v", hash, ok, err)
		}
	}
}
