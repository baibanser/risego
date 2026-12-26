// Package mfa 提供 RFC 6238 TOTP 多因素认证基础组件（v1.7.7 阶段2）：
// 密钥生成、otpauth URI、时间窗校验与重放防护。
//
// 安全提示（ADR-103）：Validate 本身不包含速率限制/账户锁定；默认 Skew=1 时同一时刻
// 有 3 个验证码有效（盲猜命中率约 3/10^6）。业务 SHOULD 使用带内置失败计数的
// AttemptLimiter（配合 middleware.LoginRateLimit/LoginRateLimitDual），或在登录/二次
// 验证入口自建等价限流与失败锁定，否则不应对公网暴露无限次 TOTP 尝试。
// ReplayGuard 传给 Allow 的 key 为不可逆摘要（不含明文密钥）。
package mfa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP 标准默认使用 HMAC-SHA1，兼容标准认证器
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// Config TOTP 参数；零值使用默认值（SHA1/HMAC、30s、6 位、±1 窗口）。
type Config struct {
	Period time.Duration // 默认 30s
	Digits int           // 默认 6（6 或 8）
	Skew   int           // 允许前后偏移步数；Strict=true 时 0 生效（仅当前时间步）
	// Strict 为 true 时严格使用 Skew 指定值（允许显式 Skew=0 禁用前后偏移）；
	// 默认 false 且 Skew=0 时保持兼容默认 ±1。
	Strict bool
}

func (c Config) withDefaults() Config {
	if c.Period <= 0 {
		c.Period = 30 * time.Second
	}
	if c.Digits == 0 {
		c.Digits = 6
	}
	if c.Skew < 0 {
		c.Skew = 0
	}
	if c.Skew == 0 && !c.Strict {
		c.Skew = 1
	}
	return c
}

// ReplayGuard 重放防护接口：同一时间步的验证码只允许使用一次。
type ReplayGuard interface {
	// Allow 首次见到 key 时返回 true 并记录（ttl 后自动过期），重复返回 false。
	Allow(key string, ttl time.Duration) bool
}

// MemoryReplayGuard 内存重放防护（单实例；多实例请用 Redis 等共享实现）。
type MemoryReplayGuard struct {
	mu      sync.Mutex
	entries map[string]time.Time
}

// NewMemoryReplayGuard 构造内存重放防护。
func NewMemoryReplayGuard() *MemoryReplayGuard {
	return &MemoryReplayGuard{entries: map[string]time.Time{}}
}

// Allow 实现 ReplayGuard。
func (g *MemoryReplayGuard) Allow(key string, ttl time.Duration) bool {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if exp, ok := g.entries[key]; ok && now.Before(exp) {
		return false
	}
	// 惰性清理过期项（容量受到验证码时间窗约束，简单扫描即可）
	for k, exp := range g.entries {
		if !now.Before(exp) {
			delete(g.entries, k)
		}
	}
	g.entries[key] = now.Add(ttl)
	return true
}

// GenerateSecret 生成 160-bit 随机密钥（Base32、无填充，适配认证器应用）。
func GenerateSecret() (string, error) {
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errs.Wrap(err, "internal_error", "mfa: 生成密钥失败")
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]), nil
}

// ProvisioningURI 生成 otpauth:// 配置 URI（供二维码/手动录入）。
func ProvisioningURI(issuer, account, secret string, cfg Config) string {
	cfg = cfg.withDefaults()
	label := url.PathEscape(issuer + ":" + account)
	periodSec := int(cfg.Period / time.Second)
	if cfg.Period < time.Second || cfg.Period%time.Second != 0 {
		periodSec = 30 // 非法 Period 不参与计算，回退默认 30s
	}
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", cfg.Digits))
	q.Set("period", fmt.Sprintf("%d", periodSec))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// HOTP 计算 RFC 4226 HOTP（HMAC-SHA1）。
func HOTP(secret string, counter uint64, digits int) (string, error) {
	if digits <= 0 {
		digits = 6
	}
	if digits > 8 {
		return "", errs.NewError("invalid_argument", "mfa: digits 超出范围")
	}
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, code%mod), nil
}

// TOTP 按时间生成 RFC 6238 一次性验证码。
// Period 必须为 >=1s 的整秒值，否则返回 invalid_argument（COR-04，ADR-103）。
func TOTP(secret string, at time.Time, cfg Config) (string, error) {
	cfg = cfg.withDefaults()
	if err := validateConfig(cfg); err != nil {
		return "", err
	}
	sec := at.Unix() / int64(cfg.Period/time.Second)
	if sec < 0 {
		return "", errs.NewError("invalid_argument", "mfa: 时间早于 Unix epoch")
	}
	counter := uint64(sec) //nolint:gosec // 已校验 sec >= 0，转换安全
	return HOTP(secret, counter, cfg.Digits)
}

// Validate 校验验证码（恒定时间比较，默认允许 ±Skew 时间步）；可选 guard 防重放。
// 配置非法（Period 非 >=1s 整秒）时返回 false。重放防护 TTL 按命中 counter 的最后
// 可接受时刻动态计算（覆盖完整 Skew 窗口，SEC-04）；guard key 为 SHA-256 摘要而非
// 明文密钥（SEC-03）。
func Validate(secret, code string, at time.Time, cfg Config, guard ...ReplayGuard) bool {
	cfg = cfg.withDefaults()
	if err := validateConfig(cfg); err != nil {
		return false
	}
	code = strings.TrimSpace(code)
	if len(code) != cfg.Digits {
		return false
	}
	periodSec := int64(cfg.Period / time.Second)
	step := at.Unix() / periodSec
	for off := -cfg.Skew; off <= cfg.Skew; off++ {
		counter := step + int64(off)
		if counter < 0 {
			continue
		}
		exp, err := HOTP(secret, uint64(counter), cfg.Digits)
		if err != nil || len(exp) != len(code) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(exp), []byte(code)) != 1 {
			continue
		}
		if len(guard) > 0 && guard[0] != nil {
			key := replayKey(secret, counter)
			// counter 的合法验证窗口截止到 (counter+Skew+1)*Period，重放记录需覆盖
			// 整个剩余窗口（SEC-04），最小 1s 吸收时钟边界误差。
			deadline := time.Unix((counter+int64(cfg.Skew)+1)*periodSec, 0)
			ttl := deadline.Sub(at)
			if ttl < time.Second {
				ttl = time.Second
			}
			if !guard[0].Allow(key, ttl) {
				return false
			}
		}
		return true
	}
	return false
}

func validateConfig(cfg Config) error {
	if cfg.Period < time.Second || cfg.Period%time.Second != 0 {
		return errs.NewError("invalid_argument",
			fmt.Sprintf("mfa: Period 必须为 >=1s 的整秒值，得到 %s", cfg.Period))
	}
	return nil
}

// replayKey 生成重放防护键：域分离 SHA-256 摘要，避免把 TOTP 主密钥写入共享存储
// 键名（SEC-03，ADR-103）。
func replayKey(secret string, counter int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("risego/mfa/replay/v1\x00%s:%d", secret, counter)))
	return hex.EncodeToString(sum[:])
}

func decodeSecret(secret string) ([]byte, error) {
	secret = strings.ToUpper(strings.TrimSpace(secret))
	secret = strings.ReplaceAll(secret, " ", "")
	secret = strings.TrimRight(secret, "=")
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	key, err := enc.DecodeString(secret)
	if err != nil {
		return nil, errs.Wrap(err, "invalid_argument", "mfa: 密钥不是合法 Base32")
	}
	if len(key) == 0 {
		return nil, errs.NewError("invalid_argument", "mfa: 密钥不能为空")
	}
	return key, nil
}

// AttemptLimiter 内置失败计数与锁定的 TOTP 校验限流器（ADR-103）。
// 用于在 mfa.Validate 之上提供按 key（如账号/IP/账号+IP）维度的失败锁定，防止
// 公网入口无限制尝试验证码；内存实现仅单实例有效，多实例需由业务使用共享存储的
// middleware 限流或在入口统一限流。
type AttemptLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	lockout     time.Duration
	entries     map[string]*attemptEntry
	now         func() time.Time
}

type attemptEntry struct {
	failures    []time.Time
	lockedUntil time.Time
	lastSeen    time.Time
}

const maxAttemptLimiterEntries = 4096

// NewAttemptLimiter 构造失败锁定限流器：window 内失败达到 maxFailures 次后锁定
// lockout；参数必须 > 0，否则返回 invalid_argument。
func NewAttemptLimiter(maxFailures int, window, lockout time.Duration) (*AttemptLimiter, error) {
	if maxFailures <= 0 || window <= 0 || lockout <= 0 {
		return nil, errs.NewError("invalid_argument",
			"mfa: NewAttemptLimiter 需要 maxFailures/window/lockout 均 > 0")
	}
	return &AttemptLimiter{
		maxFailures: maxFailures,
		window:      window,
		lockout:     lockout,
		entries:     map[string]*attemptEntry{},
		now:         time.Now,
	}, nil
}

func (l *AttemptLimiter) currentTime() time.Time {
	if l != nil && l.now != nil {
		return l.now()
	}
	return time.Now()
}

// Allow 报告 key 当前是否未处于锁定状态（不记录尝试）。
func (l *AttemptLimiter) Allow(key string) bool {
	if l == nil {
		return true
	}
	now := l.currentTime()
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return true
	}
	if now.Before(e.lockedUntil) {
		return false
	}
	if !e.lockedUntil.IsZero() {
		e.lockedUntil = time.Time{}
		e.failures = nil
	}
	e.prune(now, l.window)
	return true
}

// Reset 清除 key 的失败记录与锁定（验证成功后调用）。
func (l *AttemptLimiter) Reset(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// Validate 在 Validate 基础上按 key 做失败计数与锁定：锁定期内直接返回 false；
// 验证成功清零；失败记录一次，window 内达到 maxFailures 后锁定 lockout。
func (l *AttemptLimiter) Validate(key, secret, code string, at time.Time, cfg Config, guard ...ReplayGuard) bool {
	if l == nil {
		return Validate(secret, code, at, cfg, guard...)
	}
	if !l.Allow(key) {
		return false
	}
	if Validate(secret, code, at, cfg, guard...) {
		l.Reset(key)
		return true
	}
	now := l.currentTime()
	l.mu.Lock()
	l.recordFailureLocked(key, now)
	l.mu.Unlock()
	return false
}

func (e *attemptEntry) prune(now time.Time, window time.Duration) {
	keep := 0
	for _, t := range e.failures {
		if now.Sub(t) <= window {
			e.failures[keep] = t
			keep++
		}
	}
	e.failures = e.failures[:keep]
}

func (l *AttemptLimiter) recordFailureLocked(key string, now time.Time) {
	if e, ok := l.entries[key]; ok {
		if now.Before(e.lockedUntil) {
			e.lastSeen = now
			return
		}
		if !e.lockedUntil.IsZero() {
			e.lockedUntil = time.Time{}
			e.failures = nil
		}
		e.prune(now, l.window)
		e.failures = append(e.failures, now)
		e.lastSeen = now
		if len(e.failures) >= l.maxFailures {
			e.lockedUntil = now.Add(l.lockout)
			e.failures = nil
		}
		return
	}
	if len(l.entries) >= maxAttemptLimiterEntries {
		keep := l.window
		if l.lockout > keep {
			keep = l.lockout
		}
		for k, old := range l.entries {
			if now.Sub(old.lastSeen) > keep {
				delete(l.entries, k)
			}
		}
		if len(l.entries) >= maxAttemptLimiterEntries {
			for k := range l.entries {
				delete(l.entries, k)
				break
			}
		}
	}
	e := &attemptEntry{failures: []time.Time{now}, lastSeen: now}
	if l.maxFailures <= 1 {
		e.lockedUntil = now.Add(l.lockout)
		e.failures = nil
	}
	l.entries[key] = e
}
