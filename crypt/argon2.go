// Package crypt 提供密码学相关工具（S06/S08）：
// Argon2id 密码哈希（可配 m/t/p，PHC 格式），仅接受 argon2id——
// MD5/SHA1/bcrypt 等一律拒绝；恒定时间校验与登录路径均恒定化。
package crypt

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params Argon2id 参数（S06 可配 m/t/p）。
type Params struct {
	Memory  uint32 // KiB
	Time    uint32 // 迭代次数
	Threads uint8
	KeyLen  uint32
	SaltLen uint32
}

// DefaultParams 生产默认（OWASP 2024 建议：m=64MiB, t=3, p=4 区间内取保守值）。
func DefaultParams() Params {
	return Params{Memory: 64 * 1024, Time: 3, Threads: 4, KeyLen: 32, SaltLen: 16}
}

// TestParams 测试参数（低开销，禁止用于生产）。
func TestParams() Params {
	return Params{Memory: 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}
}

// Hasher Argon2id 哈希器。
type Hasher struct {
	p     Params
	dummy string // 同参数预生成假哈希（S08 恒定时间路径）
}

// NewHasher 构造哈希器。dummy 哈希与生产参数一致，
// 保证「用户不存在」与「密码错误」两条登录路径代价相同（S08）。
func NewHasher(p Params) *Hasher {
	h := &Hasher{p: p}
	salt := make([]byte, p.SaltLen)
	for i := range salt {
		salt[i] = byte(i)
	}
	key := argon2.IDKey([]byte("risego-dummy-user-not-exists"), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	h.dummy = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key))
	return h
}

// Hash 生成 PHC 格式：$argon2id$v=19$m=..,t=..,p=..$salt$hash。
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, h.p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("crypt: 生成盐失败: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, h.p.Time, h.p.Memory, h.p.Threads, h.p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.p.Memory, h.p.Time, h.p.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify 校验密码与哈希：仅接受 argon2id PHC（S06：MD5/SHA1 等 hash 粘贴即拒绝），
// 比较 use constant-time（subtle）。
func (h *Hasher) Verify(hash, password string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		// 非 argon2id 哈希一律拒绝，不尝试任何弱算法（S06）
		return false, errors.New("crypt: 仅支持 argon2id PHC 格式")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, fmt.Errorf("crypt: 版本解析失败: %w", err)
	}
	if version != argon2.Version {
		return false, fmt.Errorf("crypt: 不支持的 argon2 版本 %d", version)
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, fmt.Errorf("crypt: 参数解析失败: %w", err)
	}
	// 外部/导入哈希参数上限（S-02）：拒绝构造超大内存/线程参数导致 OOM 或线程风暴。
	const (
		maxMemoryKiB = 1 << 20 // 1 GiB
		maxTime      = 10
		maxThreads   = 16
	)
	if m == 0 || m > maxMemoryKiB {
		return false, fmt.Errorf("crypt: argon2 m 参数不在安全范围: %d", m)
	}
	if t == 0 || t > maxTime {
		return false, fmt.Errorf("crypt: argon2 t 参数不在安全范围: %d", t)
	}
	if p == 0 || p > maxThreads {
		return false, fmt.Errorf("crypt: argon2 p 参数不在安全范围: %d", p)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("crypt: 盐解码失败: %w", err)
	}
	if len(salt) < 8 || len(salt) > 1024 {
		return false, fmt.Errorf("crypt: 盐长度不在安全范围: %d", len(salt))
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("crypt: 哈希解码失败: %w", err)
	}
	if len(want) < 16 || len(want) > 1024 {
		return false, fmt.Errorf("crypt: 哈希长度不在安全范围: %d", len(want))
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash 生成：与哈希器同参数的恒定时间假哈希。

// VerifyOrDummy 登录路径统一入口（S08）：
// hash 为空（用户不存在）时对同参数 dummy 哈希执行同样代价的校验，
// 两条路径耗时一致，无法通过计时区分用户是否存在。
func (h *Hasher) VerifyOrDummy(hash, password string) bool {
	if hash == "" {
		_, _ = h.Verify(h.dummy, password)
		return false
	}
	ok, err := h.Verify(hash, password)
	return err == nil && ok
}
