package database

import (
	"fmt"
	"sync"
	"testing"
)

// R-11：quoteCache 为有界缓存，超限清空重建且并发安全。
func TestQuoteCacheBounded(t *testing.T) {
	quoteCache.mu.Lock()
	old := quoteCache.m
	quoteCache.m = make(map[string]string, 16)
	quoteCache.mu.Unlock()
	defer func() {
		quoteCache.mu.Lock()
		quoteCache.m = old
		quoteCache.mu.Unlock()
	}()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < maxQuoteCacheEntries/2+50; i++ {
				name := fmt.Sprintf("col_%d_%d", base, i)
				q, err := quote(name)
				if err != nil || q != `"`+name+`"` {
					t.Errorf("quote(%q)=%q,%v", name, q, err)
					return
				}
			}
		}(g * maxQuoteCacheEntries)
	}
	wg.Wait()
	quoteCache.mu.RLock()
	n := len(quoteCache.m)
	quoteCache.mu.RUnlock()
	if n > maxQuoteCacheEntries {
		t.Fatalf("quoteCache 超出上限: %d > %d", n, maxQuoteCacheEntries)
	}
	if q, err := quote("user"); err != nil || q != `"user"` {
		t.Fatalf("quote 结果异常: %q %v", q, err)
	}
}
