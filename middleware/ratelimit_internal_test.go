package middleware

import (
	"fmt"
	"hash/fnv"
	"sync"
	"testing"
	"time"
)

func newTestIP(n, maxPerShard int, idleTTL time.Duration) *ipLimiter {
	return &ipLimiter{
		rate:        float64(n),
		burst:       float64(n),
		idleTTL:     idleTTL,
		maxPerShard: maxPerShard,
	}
}

// keysForShard 生成哈希到指定分片的 n 个 key（验证单分片淘汰/清扫行为）。
func keysForShard(shard uint32, n int) []string {
	out := make([]string, 0, n)
	for i := 0; len(out) < n; i++ {
		k := fmt.Sprintf("k-%d", i)
		if hashShard(k) == shard {
			out = append(out, k)
		}
	}
	return out
}

// SEC-003：大量不同 key 不会造成无界内存增长（分片超限驱逐最旧）。
func TestRateLimitKeyCap(t *testing.T) {
	s := newTestIP(1000, 4, time.Hour)
	for i := 0; i < 2000; i++ {
		_, _ = s.allow(fmt.Sprintf("key-%d", i))
	}
	if got := s.keyCount(); got > rateShardCount*4 {
		t.Fatalf("key 数应被限制在 %d 以内, got %d", rateShardCount*4, got)
	}
	// 单分片内容量上限
	keys := keysForShard(0, 100)
	for _, k := range keys {
		_, _ = s.allow(k)
	}
	s.shards[0].mu.Lock()
	n := len(s.shards[0].store)
	s.shards[0].mu.Unlock()
	if n > 4 {
		t.Fatalf("分片 key 数应被限制在 maxPerShard=4, got %d", n)
	}
}

// SEC-003：过期 key 能被清理（低频清扫 + 惰性淘汰）。
func TestRateLimitIdleExpiry(t *testing.T) {
	s := newTestIP(1000, 100, 200*time.Millisecond)
	keys := keysForShard(0, 64)
	for i := 0; i < 40; i++ {
		if ok, _ := s.allow(keys[i]); !ok {
			t.Fatal("突发期内应允许")
		}
	}
	if len(s.shards[0].store) != 40 {
		t.Fatalf("未过期前 key 应保留: %d", len(s.shards[0].store))
	}
	time.Sleep(250 * time.Millisecond)
	more := keysForShard(0, 100)
	for i := 40; i < 80; i++ { // 触发本片清扫，旧 key 过期删除
		_, _ = s.allow(more[i])
	}
	for i := 0; i < 40; i++ {
		if _, ok := s.shards[0].store[keys[i]]; ok {
			t.Fatalf("key %s 空闲过期后仍存在", keys[i])
		}
	}
}

// SEC-003：容量紧张时优先清扫过期 key，不足才驱逐最旧。
func TestRateLimitEvictPrefersExpired(t *testing.T) {
	s := newTestIP(1000, 2, 100*time.Millisecond)
	keys := keysForShard(0, 3)
	a, b, c := keys[0], keys[1], keys[2]
	_, _ = s.allow(a)
	time.Sleep(150 * time.Millisecond) // a 已过期
	_, _ = s.allow(b)
	_, _ = s.allow(c) // 超分片容量：先清扫过期的 a，不应驱逐 b/c
	s.shards[0].mu.Lock()
	defer s.shards[0].mu.Unlock()
	if len(s.shards[0].store) != 2 {
		t.Fatalf("shard store=%d", len(s.shards[0].store))
	}
	if _, ok := s.shards[0].store[a]; ok {
		t.Fatal("过期的 a 应被清扫而非驱逐他人")
	}
	if _, ok := s.shards[0].store[c]; !ok {
		t.Fatal("最新的 c 不应被驱逐")
	}
}

// SEC-003：并发压力下功能正确且无竞态（配合 -race）。
func TestRateLimitConcurrent(t *testing.T) {
	s := newTestIP(10, 64, time.Minute)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_, _ = s.allow(fmt.Sprintf("k-%d-%d", w, i))
			}
		}(w)
	}
	wg.Wait()
	if got := s.keyCount(); got > rateShardCount*64 {
		t.Fatalf("key 数超上限: %d", got)
	}
}

// v1.7.7：P2-07 复核为原报告误报（基线已有参数校验）；补回归锁定非法参数 panic。
func TestRateLimitKeyInvalidParamsPanic(t *testing.T) {
	cases := []struct {
		n      int
		window time.Duration
	}{
		{0, time.Second},
		{-1, time.Second},
		{10, 0},
		{10, -time.Second},
	}
	for _, tc := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("RateLimitKey(n=%d, window=%v) 应构造期 panic", tc.n, tc.window)
				}
			}()
			RateLimit(tc.n, tc.window)
		}()
	}
}

// 回归 P-08：hashShard 与 fnv.New32a 结果一致且零分配；LRU 链表与 map 一致。
func TestHashShardZeroAllocAndLRUConsistency(t *testing.T) {
	for _, key := range []string{"192.168.1.1", "k-1", "", "用户-中文"} {
		h := fnv.New32a()
		_, _ = h.Write([]byte(key))
		if want := h.Sum32() % rateShardCount; hashShard(key) != want {
			t.Fatalf("hashShard(%q)=%d want %d", key, hashShard(key), want)
		}
	}
	if allocs := testing.AllocsPerRun(1000, func() { _ = hashShard("192.168.1.1") }); allocs != 0 {
		t.Fatalf("hashShard 应零分配，实际 %v", allocs)
	}

	s := newTestIP(1000, 8, time.Minute)
	keys := keysForShard(0, 40)
	for _, k := range keys {
		_, _ = s.allow(k)
	}
	sh := &s.shards[0]
	sh.mu.Lock()
	defer sh.mu.Unlock()
	count := 0
	for l := sh.head; l != nil; l = l.next {
		if sh.store[l.key] != l {
			t.Fatalf("LRU 节点 %q 与 store 不一致", l.key)
		}
		count++
	}
	if count != len(sh.store) || count > 8 {
		t.Fatalf("LRU 链表长度 %d 与 store=%d 不符或超上限", count, len(sh.store))
	}
	// 尾节点 next 必须为 nil 且反向遍历一致
	rev := 0
	for l := sh.tail; l != nil; l = l.prev {
		rev++
	}
	if rev != count {
		t.Fatalf("反向链表长度 %d != %d", rev, count)
	}
}
