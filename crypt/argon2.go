// Package crypt 提供密码学相关工具（S06/S08）：
// Argon2id 密码哈希（可配 m/t/p，PHC 格式），仅接受 argon2id——
// MD5/SHA1/bcrypt 等一律拒绝；恒定时间校验与登录路径均恒定化。
package crypt

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/baibanser/risego/v2/errs"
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

// 参数安全边界（同时用于 NewHasher 校验与 Verify 外部哈希边界）。
const (
	minMemoryKiB = 1024 // 1 MiB 安全下界（拒绝外部极弱参数哈希）
	minThreads   = 1
	minTime      = 1
	maxMemoryKiB = 1 << 20 // 1 GiB
	maxTime      = 10
	maxThreads   = 16
	minKeyLen    = 16
	maxKeyLen    = 1024
	minSaltLen   = 8
	maxSaltLen   = 1024
)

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
	err   error  // 构造参数非法时保留错误，Hash/Verify 返回而非 panic
}

// normalizeParams 将零值字段补为安全默认（非法边界不修正，由 validateParams 校验）。
func normalizeParams(p Params) Params {
	def := DefaultParams()
	if p.Memory == 0 {
		p.Memory = def.Memory
	}
	if p.Time == 0 {
		p.Time = def.Time
	}
	if p.Threads == 0 {
		p.Threads = def.Threads
	}
	if p.KeyLen == 0 {
		p.KeyLen = def.KeyLen
	}
	if p.SaltLen == 0 {
		p.SaltLen = def.SaltLen
	}
	return p
}

// validateParams 校验参数边界。
func validateParams(p Params) error {
	switch {
	case p.Memory < minMemoryKiB || p.Memory > maxMemoryKiB:
		return fmt.Errorf("memory=%d 不在 %d..%d KiB 范围", p.Memory, minMemoryKiB, maxMemoryKiB)
	case p.Time == 0 || p.Time > maxTime:
		return fmt.Errorf("time=%d 不在 1..%d 范围", p.Time, maxTime)
	case p.Threads == 0 || p.Threads > maxThreads:
		return fmt.Errorf("threads=%d 不在 1..%d 范围", p.Threads, maxThreads)
	case p.KeyLen < minKeyLen || p.KeyLen > maxKeyLen:
		return fmt.Errorf("keyLen=%d 不在 %d..%d 范围", p.KeyLen, minKeyLen, maxKeyLen)
	case p.SaltLen < minSaltLen || p.SaltLen > maxSaltLen:
		return fmt.Errorf("saltLen=%d 不在 %d..%d 范围", p.SaltLen, minSaltLen, maxSaltLen)
	}
	return nil
}

// NewHasher 构造哈希器。dummy 哈希与生产参数一致，
// 保证「用户不存在」与「密码错误」两条登录路径代价相同（S08）。
// 零值参数按安全默认补齐；越界参数不会 panic 或分配大内存，而是保存参数错误由 Hash/Verify 返回。
func NewHasher(p Params) *Hasher {
	p = normalizeParams(p)
	h := &Hasher{p: p}
	if err := validateParams(p); err != nil {
		h.err = errs.NewError("invalid_argument", "crypt: 非法 Argon2 参数: "+err.Error())
		return h
	}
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
	if h == nil {
		return "", errs.NewError("invalid_argument", "crypt: Hasher 不能为空")
	}
	if h.err != nil {
		return "", h.err
	}
	salt := make([]byte, h.p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", errs.Wrap(err, "internal_error", "crypt: 生成盐失败")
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
	if h == nil {
		return false, errs.NewError("invalid_argument", "crypt: Hasher 不能为空")
	}
	if h.err != nil {
		return false, h.err
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		// 非 argon2id 哈希一律拒绝，不尝试任何弱算法（S06）
		return false, errs.NewError("invalid_argument", "crypt: 仅支持 argon2id PHC 格式")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, errs.Wrap(err, "invalid_argument", "crypt: 版本解析失败")
	}
	if version != argon2.Version {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: 不支持的 argon2 版本 %d", version))
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, errs.Wrap(err, "invalid_argument", "crypt: 参数解析失败")
	}
	// 外部/导入哈希参数上下界（S-02）：拒绝超大内存/线程导致 OOM/线程风暴，也拒绝极弱参数。
	if m < minMemoryKiB || m > maxMemoryKiB {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: argon2 m 参数不在安全范围: %d", m))
	}
	if t < minTime || t > maxTime {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: argon2 t 参数不在安全范围: %d", t))
	}
	if p < minThreads || p > maxThreads {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: argon2 p 参数不在安全范围: %d", p))
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, errs.Wrap(err, "invalid_argument", "crypt: 盐解码失败")
	}
	if len(salt) < 8 || len(salt) > 1024 {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: 盐长度不在安全范围: %d", len(salt)))
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, errs.Wrap(err, "invalid_argument", "crypt: 哈希解码失败")
	}
	if len(want) < 16 || len(want) > 1024 {
		return false, errs.NewError("invalid_argument", fmt.Sprintf("crypt: 哈希长度不在安全范围: %d", len(want)))
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want))) //nolint:gosec // len(want) 已校验在 16..1024 内，转换安全
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash 生成：与哈希器同参数的恒定时间假哈希。

// VerifyOrDummy 登录路径统一入口（S08）：
// hash 为空（用户不存在）时对同参数 dummy 哈希执行同样代价的校验，
// 两条路径耗时一致，无法通过计时区分用户是否存在。
func (h *Hasher) VerifyOrDummy(hash, password string) bool {
	if h == nil || h.err != nil || h.dummy == "" {
		return false
	}
	if hash == "" {
		_, _ = h.Verify(h.dummy, password)
		return false
	}
	ok, err := h.Verify(hash, password)
	if err != nil {
		// 损坏/不支持/参数越界的非空哈希同样执行一次 dummy 代价计算，避免与空哈希路径产生计时差。
		_, _ = h.Verify(h.dummy, password)
		return false
	}
	return ok
}
