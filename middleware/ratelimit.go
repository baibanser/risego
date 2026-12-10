package middleware

import (
	"sync"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// rateLimiter 内存令牌桶（S14）。v1 仅单实例内存实现；
// Redis 令牌桶随 M6 提供（多实例部署必须切换），接口保持一致。
type rateLimiter struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	rate   float64 // tokens per second
	burst  float64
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

type ipLimiter struct {
	mu    sync.Mutex
	store map[string]*rateLimiter
	rate  float64
	burst float64
}

func (s *ipLimiter) allow(key string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.store[key]
	if !ok {
		l = &rateLimiter{tokens: s.burst, last: now, rate: s.rate, burst: s.burst}
		s.store[key] = l
	}
	return l.allow(now)
}

// RateLimit 按 IP 限流：window 内最多 n 个请求（令牌桶，突发上限 n）。
// 命中返回 429 包络（errs.ErrRateLimited）并带 Retry-After 头。
func RateLimit(n int, window time.Duration) risego.Middleware {
	return RateLimitKey(n, window, func(c *risego.Context) string {
		return c.Request().RemoteAddr
	})
}

// RateLimitKey 自定义限流键（如认证后的用户 ID）。
func RateLimitKey(n int, window time.Duration, key func(c *risego.Context) string) risego.Middleware {
	if n <= 0 || window <= 0 {
		panic("middleware: RateLimit 参数必须 > 0")
	}
	store := &ipLimiter{
		store: map[string]*rateLimiter{},
		rate:  float64(n) / window.Seconds(),
		burst: float64(n),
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
