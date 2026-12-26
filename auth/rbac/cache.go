// 权限 TTL 缓存（单实例/单 Store 实例专用；ADR-013 预留优化，v1.7.9 起明确限制/Deprecated）。
// 进程内 map + Mutex；任一写方法清空整个缓存（保守正确，但仅作用于当前 Store 实例）。
package rbac

import (
	"slices"
	"sync"
	"time"
)

// maxPermCacheEntries 权限缓存硬上限：防止纯读流量下面对不同用户访问时 map 随历史
// distinct userID 单调增长（PERF-02，ADR-103）。
const maxPermCacheEntries = 4096

type cacheEntry struct {
	perms []string
	exp   time.Time
}

type permCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[int64]cacheEntry
}

func (c *permCache) get(userID int64) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	e, ok := c.entries[userID]
	if !ok {
		return nil, false
	}
	if now.After(e.exp) {
		delete(c.entries, userID)
		return nil, false
	}
	// 返回副本，避免调用方原地修改污染缓存（PERF-02）。
	return slices.Clone(e.perms), true
}

func (c *permCache) put(userID int64, perms []string) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[userID]; !exists && len(c.entries) >= maxPermCacheEntries {
		for k, e := range c.entries {
			if now.After(e.exp) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxPermCacheEntries {
			// 仍超上限：淘汰一个任意条目（容量受限，仅做兜底防增长）。
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	// 存储副本，隔离调用方后续修改（PERF-02）。
	c.entries[userID] = cacheEntry{perms: slices.Clone(perms), exp: now.Add(c.ttl)}
}

func (c *permCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[int64]cacheEntry{}
}
