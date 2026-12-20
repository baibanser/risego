// Package mfa 提供 RFC 6238 TOTP 多因素认证基础组件（v1.7.7 阶段2）：
// 密钥生成、otpauth URI、时间窗校验与重放防护。
package mfa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP 标准默认使用 HMAC-SHA1，兼容标准认证器
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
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
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprintf("%d", cfg.Digits))
	q.Set("period", fmt.Sprintf("%d", int(cfg.Period.Seconds())))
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
func TOTP(secret string, at time.Time, cfg Config) (string, error) {
	cfg = cfg.withDefaults()
	sec := at.Unix() / int64(cfg.Period.Seconds())
	if sec < 0 {
		return "", errs.NewError("invalid_argument", "mfa: 时间早于 Unix epoch")
	}
	counter := uint64(sec) //nolint:gosec // 已校验 sec >= 0，转换安全
	return HOTP(secret, counter, cfg.Digits)
}

// Validate 校验验证码（恒定时间比较，默认允许 ±Skew 时间步）；可选 guard 防重放。
func Validate(secret, code string, at time.Time, cfg Config, guard ...ReplayGuard) bool {
	cfg = cfg.withDefaults()
	code = strings.TrimSpace(code)
	if len(code) != cfg.Digits {
		return false
	}
	step := at.Unix() / int64(cfg.Period.Seconds())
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
			key := fmt.Sprintf("%s:%d", secret, counter)
			if !guard[0].Allow(key, 2*cfg.Period) {
				return false
			}
		}
		return true
	}
	return false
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
