package database

import (
	"fmt"
	"sync"
	"testing"
)

// R-11/P-07：quoteCache 分片有界（总容量 ≤4096），并发安全且超限仅清空单分片。
func TestQuoteCacheBounded(t *testing.T) {
	old := quoteCache
	quoteCache = newQuoteCacheStore()
	defer func() { quoteCache = old }()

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
	total := 0
	for i, sh := range quoteCache.shards {
		sh.mu.RLock()
		n := len(sh.m)
		sh.mu.RUnlock()
		if n > quoteCacheShardCap {
			t.Fatalf("quoteCache 分片 %d 超出上限: %d > %d", i, n, quoteCacheShardCap)
		}
		total += n
	}
	if total > maxQuoteCacheEntries {
		t.Fatalf("quoteCache 超出总上限: %d > %d", total, maxQuoteCacheEntries)
	}
	if q, err := quote("user"); err != nil || q != `"user"` {
		t.Fatalf("quote 结果异常: %q %v", q, err)
	}
	// 非法标识符不缓存
	if _, err := quote("bad-col"); err == nil {
		t.Fatal("非法标识符应报错")
	}
	if _, ok := quoteCache.get("bad-col"); ok {
		t.Fatal("非法标识符不得进入缓存")
	}
}
