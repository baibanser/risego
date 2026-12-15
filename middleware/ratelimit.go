package middleware

import (
	"hash/fnv"
	"sync"
	"time"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// rateLimiter 单 key 令牌桶状态（v1.7.4 P-04：锁提升到分片，单 key 无独立互斥锁）。
type rateLimiter struct {
	tokens   float64
	last     time.Time
	lastSeen time.Time // 最后使用时间（分片锁下读写），用于空闲淘汰
	rate     float64   // tokens per second
	burst    float64
}

func (l *rateLimiter) allow(now time.Time) bool {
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

// SEC-003 内存淘汰策略 + v1.7.4 P-04 分片：
//   - 按 key 哈希到 64 个分片，每片独立互斥锁与 map，降低热点 key 竞争；
//   - 惰性淘汰：命中时发现空闲超过 idleTTL 即删除重建；
//   - 低频清扫：每片每 32 次操作清理本片过期 key；
//   - 分片容量上限：超过 maxPerShard 时先清扫再驱逐本片最旧 key。
const (
	rateShardCount     = 64
	rateSweepInterval  = 32
	rateDefaultMaxKeys = 65536
)

type limiterShard struct {
	mu    sync.Mutex
	store map[string]*rateLimiter
	ops   int
}

type ipLimiter struct {
	shards      [rateShardCount]limiterShard
	rate        float64
	burst       float64
	idleTTL     time.Duration
	maxPerShard int
}

func hashShard(key string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return h.Sum32() % rateShardCount
}

func (s *ipLimiter) allow(key string) bool {
	now := time.Now()
	sh := &s.shards[hashShard(key)]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.store == nil {
		sh.store = map[string]*rateLimiter{}
	}
	sh.ops++
	if sh.ops%rateSweepInterval == 0 {
		s.sweepShardLocked(sh, now)
	}
	l, ok := sh.store[key]
	if ok && now.Sub(l.lastSeen) > s.idleTTL {
		delete(sh.store, key) // 惰性淘汰空闲过期的 key
		ok = false
	}
	if ok {
		l.lastSeen = now
		return l.allow(now)
	}
	limit := s.maxPerShard
	if limit <= 0 {
		limit = 1
	}
	for len(sh.store) >= limit {
		s.sweepShardLocked(sh, now)
		if len(sh.store) < limit {
			break
		}
		evictOldestLocked(sh)
	}
	l = &rateLimiter{tokens: s.burst, last: now, rate: s.rate, burst: s.burst, lastSeen: now}
	sh.store[key] = l
	return l.allow(now)
}

func (s *ipLimiter) sweepShardLocked(sh *limiterShard, now time.Time) {
	for k, l := range sh.store {
		if now.Sub(l.lastSeen) > s.idleTTL {
			delete(sh.store, k)
		}
	}
}

func evictOldestLocked(sh *limiterShard) {
	oldestKey := ""
	var oldest time.Time
	first := true
	for k, l := range sh.store {
		if first || l.lastSeen.Before(oldest) {
			oldestKey, oldest, first = k, l.lastSeen, false
		}
	}
	if !first {
		delete(sh.store, oldestKey)
	}
}

func (s *ipLimiter) keyCount() int {
	total := 0
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.Lock()
		total += len(sh.store)
		sh.mu.Unlock()
	}
	return total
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
	maxPerShard := (rateDefaultMaxKeys + rateShardCount - 1) / rateShardCount
	store := &ipLimiter{
		rate:        float64(n) / window.Seconds(),
		burst:       float64(n),
		idleTTL:     2 * window, // SEC-003：空闲过期淘汰
		maxPerShard: maxPerShard,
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
