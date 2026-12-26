package middleware

import (
	"math"
	"sync"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
)

// rateLimiter 单 key 令牌桶状态（v1.7.4 P-04：锁提升到分片；P-08：内嵌 LRU 链表节点）。
type rateLimiter struct {
	tokens   float64
	last     time.Time
	lastSeen time.Time // 最后使用时间（分片锁下读写），用于空闲淘汰/LRU 排序
	rate     float64   // tokens per second
	burst    float64
	key      string
	prev     *rateLimiter
	next     *rateLimiter
}

func (l *rateLimiter) allow(now time.Time) (bool, int) {
	elapsed := now.Sub(l.last).Seconds()
	l.tokens += elapsed * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = now
	if l.tokens < 1 {
		// 与 RedisRateLimit Lua 同一口径：按当前令牌缺口计算补足时间（秒，向上取整，最小 1）
		retry := int(math.Ceil((1 - l.tokens) / l.rate))
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	l.tokens--
	return true, 0
}

// SEC-003 内存淘汰策略 + v1.7.4 P-04 分片 + P-08 O(1) LRU：
//   - 按内联 FNV-1a 哈希到 64 个分片，每片独立互斥锁与 map，降低热点 key 竞争；
//   - 每片维护按 lastSeen 有序的 LRU 双向链表（头最新、尾最旧）；
//   - 命中惰性淘汰空闲过期 key 并移到头部；新 key 插入前从尾清理全部过期项（均摊 O(1)）；
//   - 分片容量上限：满时先清过期再驱逐尾部最旧 key，不再全表扫描。
const (
	rateShardCount     = 64
	rateDefaultMaxKeys = 65536
)

type limiterShard struct {
	mu    sync.Mutex
	store map[string]*rateLimiter
	head  *rateLimiter // LRU 头（最近使用）
	tail  *rateLimiter // LRU 尾（最久未使用）
}

type ipLimiter struct {
	shards      [rateShardCount]limiterShard
	rate        float64
	burst       float64
	idleTTL     time.Duration
	maxPerShard int
}

// hashShard 内联 FNV-1a 32 位哈希取分片（与 fnv.New32a().Sum32()%64 等价，零分配）。
func hashShard(key string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	h := uint32(offset32)
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= prime32
	}
	return h & (rateShardCount - 1)
}

func (sh *limiterShard) unlinkLocked(l *rateLimiter) {
	if l.prev != nil {
		l.prev.next = l.next
	} else if sh.head == l {
		sh.head = l.next
	}
	if l.next != nil {
		l.next.prev = l.prev
	} else if sh.tail == l {
		sh.tail = l.prev
	}
	l.prev, l.next = nil, nil
}

func (sh *limiterShard) pushFrontLocked(l *rateLimiter) {
	l.prev = nil
	l.next = sh.head
	if sh.head != nil {
		sh.head.prev = l
	} else {
		sh.tail = l
	}
	sh.head = l
}

func (sh *limiterShard) moveFrontLocked(l *rateLimiter) {
	if sh.head == l {
		return
	}
	sh.unlinkLocked(l)
	sh.pushFrontLocked(l)
}

func (sh *limiterShard) removeLocked(l *rateLimiter) {
	sh.unlinkLocked(l)
	delete(sh.store, l.key)
}

// sweepExpiredLocked 从尾部移除全部空闲过期项（LRU 顺序保证过期项连续位于尾部），均摊 O(1)。
func (sh *limiterShard) sweepExpiredLocked(now time.Time, idleTTL time.Duration) {
	for sh.tail != nil && now.Sub(sh.tail.lastSeen) > idleTTL {
		sh.removeLocked(sh.tail)
	}
}

func (sh *limiterShard) evictTailLocked() {
	if sh.tail != nil {
		sh.removeLocked(sh.tail)
	}
}

func (s *ipLimiter) allow(key string) (bool, int) {
	now := time.Now()
	sh := &s.shards[hashShard(key)]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.store == nil {
		sh.store = map[string]*rateLimiter{}
	}
	l, ok := sh.store[key]
	if ok && now.Sub(l.lastSeen) > s.idleTTL {
		sh.removeLocked(l) // 惰性淘汰空闲过期 key
		ok = false
	}
	if ok {
		l.lastSeen = now
		sh.moveFrontLocked(l)
		return l.allow(now)
	}
	limit := s.maxPerShard
	if limit <= 0 {
		limit = 1
	}
	sh.sweepExpiredLocked(now, s.idleTTL)
	for len(sh.store) >= limit {
		sh.evictTailLocked()
	}
	l = &rateLimiter{tokens: s.burst, last: now, rate: s.rate, burst: s.burst, lastSeen: now, key: key}
	sh.store[key] = l
	sh.pushFrontLocked(l)
	return l.allow(now)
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
			if ok, retry := store.allow(key(c)); !ok {
				c.Response().Header().Set("Retry-After", itoa(max(1, retry)))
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
