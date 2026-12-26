package rbac

import (
	"fmt"
	"testing"
	"time"
)

// PERF-02：缓存条目有容量上限、过期项访问淘汰且切片不共享（ADR-103）。
func TestReviewCSPPermCacheBoundedAndIsolated(t *testing.T) {
	c := &permCache{ttl: time.Hour, entries: map[int64]cacheEntry{}}
	for i := int64(0); i < maxPermCacheEntries+128; i++ {
		c.put(i, []string{fmt.Sprintf("p%d", i)})
	}
	if len(c.entries) > maxPermCacheEntries {
		t.Fatalf("缓存条目超过上限: %d > %d", len(c.entries), maxPermCacheEntries)
	}

	c2 := &permCache{ttl: time.Hour, entries: map[int64]cacheEntry{}}
	in := []string{"a", "b"}
	c2.put(1, in)
	in[0] = "mutated-input"
	got, ok := c2.get(1)
	if !ok || len(got) != 2 || got[0] != "a" {
		t.Fatalf("put 未隔离调用方切片修改: %v %v", got, ok)
	}
	got[0] = "mutated-output"
	got2, _ := c2.get(1)
	if got2[0] != "a" {
		t.Fatalf("get 未返回副本，缓存被污染: %v", got2)
	}

	// 过期条目 get 应删除，避免纯读流量下陈旧项常驻。
	c2.mu.Lock()
	c2.entries[2] = cacheEntry{perms: []string{"old"}, exp: time.Now().Add(-time.Second)}
	c2.mu.Unlock()
	if _, ok := c2.get(2); ok {
		t.Fatal("过期条目不应命中")
	}
	c2.mu.Lock()
	_, still := c2.entries[2]
	c2.mu.Unlock()
	if still {
		t.Fatal("过期条目 get 后应被删除")
	}
}
