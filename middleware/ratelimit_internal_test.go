package middleware

import (
	"sync"
	"testing"
	"time"
)

func newTestIP(n, maxKeys int, idleTTL time.Duration) *ipLimiter {
	return &ipLimiter{
		store:   map[string]*rateLimiter{},
		rate:    float64(n),
		burst:   float64(n),
		idleTTL: idleTTL,
		maxKeys: maxKeys,
	}
}

// SEC-003：大量不同 key 不会造成无界内存增长（超过 maxKeys 驱逐最旧）。
func TestRateLimitKeyCap(t *testing.T) {
	s := newTestIP(1000, 10, time.Hour)
	for i := 0; i < 100; i++ {
		s.allow("k" + itoa(i))
	}
	if len(s.store) != 10 {
		t.Fatalf("key 数应被限制在 maxKeys=10, got %d", len(s.store))
	}
}

// SEC-003：过期 key 能被清理（低频清扫 + 惰性淘汰）。
func TestRateLimitIdleExpiry(t *testing.T) {
	s := newTestIP(1000, 100, 5*time.Millisecond)
	for i := 0; i < 40; i++ { // > rateSweepInterval，触发全量清扫
		if !s.allow("k" + itoa(i)) {
			t.Fatal("突发期内应允许")
		}
	}
	if len(s.store) != 40 {
		t.Fatalf("未过期前 key 应保留: %d", len(s.store))
	}
	time.Sleep(10 * time.Millisecond)
	for i := 40; i < 80; i++ { // 再次触发清扫，旧 key 全部过期删除
		_ = s.allow("k" + itoa(i))
	}
	if len(s.store) != 40 {
		t.Fatalf("过期 key 应被清扫: %d", len(s.store))
	}
	for i := 0; i < 40; i++ {
		if _, ok := s.store["k"+itoa(i)]; ok {
			t.Fatalf("key k%d 空闲过期后仍存在", i)
		}
	}
}

// SEC-003：容量紧张时优先清扫过期 key，不足才驱逐最旧。
func TestRateLimitEvictPrefersExpired(t *testing.T) {
	s := newTestIP(1000, 2, 5*time.Millisecond)
	_ = s.allow("a")
	time.Sleep(10 * time.Millisecond) // a 已过期
	_ = s.allow("b")
	_ = s.allow("c") // 超 maxKeys：先清扫过期的 a，不应驱逐 b/c
	if len(s.store) != 2 {
		t.Fatalf("store=%d", len(s.store))
	}
	if _, ok := s.store["a"]; ok {
		t.Fatal("过期的 a 应被清扫而非驱逐他人")
	}
	if _, ok := s.store["c"]; !ok {
		t.Fatal("最新的 c 不应被驱逐")
	}
}

// SEC-003：并发压力下功能正确且无竞态（配合 -race）。
func TestRateLimitConcurrent(t *testing.T) {
	s := newTestIP(10, 4096, time.Minute)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_ = s.allow("k" + itoa(w*1000+i))
			}
		}(w)
	}
	wg.Wait()
	if len(s.store) > 4096 {
		t.Fatalf("key 数超上限: %d", len(s.store))
	}
}
