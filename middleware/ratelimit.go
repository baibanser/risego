package middleware

import (
	"sync"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// rateLimiter 内存令牌桶（S14）：仅单实例语义；多实例部署使用
// RedisRateLimit（Q2b 已交付，滑动窗口语义一致）。
type rateLimiter struct {
	mu       sync.Mutex
	tokens   float64
	last     time.Time
	lastSeen time.Time // SEC-003：最后使用时间（仅 ipLimiter 外层锁下读写），用于空闲淘汰
	rate     float64   // tokens per second
	burst    float64
}

func (l *rateLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	elapsed := now.Sub(l.last).Seconds()
	l.tokens += elapsed * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// SEC-003 内存淘汰策略（防止 key 无界增长）：
//   - 惰性淘汰：命中时发现空闲超过 idleTTL 即删除重建；
//   - 低频清扫：每 rateSweepInterval 次 allow 做一次全量过期扫描（摊还 O(n/32)，不逐请求扫描）；
//   - 数量上限：超过 maxKeys 时先清扫过期，仍超限则按 lastSeen 驱逐最旧 key。
//
// 清理全部在 ipLimiter.mu 持锁下进行，与查找/插入互斥，无并发竞态、无常驻 goroutine。
const (
	rateSweepInterval  = 32
	rateDefaultMaxKeys = 65536
)

type ipLimiter struct {
	mu      sync.Mutex
	store   map[string]*rateLimiter
	rate    float64
	burst   float64
	idleTTL time.Duration
	maxKeys int
	ops     int
}

func (s *ipLimiter) allow(key string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops++
	if s.ops%rateSweepInterval == 0 {
		s.sweepLocked(now)
	}
	l, ok := s.store[key]
	if ok && now.Sub(l.lastSeen) > s.idleTTL {
		delete(s.store, key) // 惰性淘汰空闲过期的 key
		ok = false
	}
	if ok {
		l.lastSeen = now
		return l.allow(now)
	}
	for len(s.store) >= s.maxKeys {
		s.sweepLocked(now)
		if len(s.store) < s.maxKeys {
			break
		}
		s.evictOldestLocked()
	}
	l = &rateLimiter{tokens: s.burst, last: now, rate: s.rate, burst: s.burst, lastSeen: now}
	s.store[key] = l
	return l.allow(now)
}

func (s *ipLimiter) sweepLocked(now time.Time) {
	for k, l := range s.store {
		if now.Sub(l.lastSeen) > s.idleTTL {
			delete(s.store, k)
		}
	}
}

func (s *ipLimiter) evictOldestLocked() {
	oldestKey := ""
	var oldest time.Time
	first := true
	for k, l := range s.store {
		if first || l.lastSeen.Before(oldest) {
			oldestKey, oldest, first = k, l.lastSeen, false
		}
	}
	if !first {
		delete(s.store, oldestKey)
	}
}

// RateLimit 按 IP 限流：window 内最多 n 个请求（令牌桶，突发上限 n）。
// 键 = Context.ClientIP()（Q2a：去掉端口的直连 IP；配置受信代理后经
// X-Forwarded-For 解析），换 TCP 连接/端口不可绕过。
// 单实例内存实现；多实例部署使用 RedisRateLimit（Q2b）。
// 命中返回 429 包络（errs.ErrRateLimited）并带 Retry-After 头。
func RateLimit(n int, window time.Duration) risego.Middleware {
	return RateLimitKey(n, window, func(c *risego.Context) string {
		return c.ClientIP()
	})
}

// RateLimitKey 自定义限流键（如认证后的用户 ID）。
func RateLimitKey(n int, window time.Duration, key func(c *risego.Context) string) risego.Middleware {
	if n <= 0 || window <= 0 {
		panic("middleware: RateLimit 参数必须 > 0")
	}
	store := &ipLimiter{
		store:   map[string]*rateLimiter{},
		rate:    float64(n) / window.Seconds(),
		burst:   float64(n),
		idleTTL: 2 * window, // SEC-003：空闲过期淘汰
		maxKeys: rateDefaultMaxKeys,
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			if !store.allow(key(c)) {
				c.Response().Header().Set("Retry-After", itoa(max(1, int(window.Seconds()))))
				return errs.ErrRateLimited
			}
			return next(c)
		}
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
