// 权限 TTL 缓存（单实例/单 Store 实例专用；ADR-013 预留优化，v1.7.9 起明确限制/Deprecated）。
// 进程内 map + Mutex；任一写方法清空整个缓存（保守正确，但仅作用于当前 Store 实例）。
package rbac

import (
	"sync"
	"time"
)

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
	e, ok := c.entries[userID]
	if !ok || time.Now().After(e.exp) {
		return nil, false
	}
	return e.perms, true
}

func (c *permCache) put(userID int64, perms []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[userID] = cacheEntry{perms: perms, exp: time.Now().Add(c.ttl)}
}

func (c *permCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[int64]cacheEntry{}
}
