package memory

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// 回归 P-09：到期小根堆清理不会因覆盖旧条目而误删新值，且堆能清理已过期项。
func TestExpiryHeapOverwriteAndCleanup(t *testing.T) {
	s := New()
	ctx := context.Background()
	if err := s.Set(ctx, "k", []byte("v1"), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// 覆盖为长 TTL：旧堆条目移除，到期后不得删除新值
	if err := s.Set(ctx, "k", []byte("v2"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "short", []byte("s"), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	// 触发一次写操作推进堆清理
	if err := s.Set(ctx, "trigger", []byte("t"), time.Minute); err != nil {
		t.Fatal(err)
	}
	s.mu.RLock()
	_, shortExists := s.items["short"]
	s.mu.RUnlock()
	if shortExists {
		t.Fatal("过期条目应由到期堆清理")
	}
	if v, err := s.Get(ctx, "k"); err != nil || string(v) != "v2" {
		t.Fatalf("覆盖后的新值不得被旧堆条目误删: %q %v", v, err)
	}
	// 删除同步摘堆后，新增条目正常
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "k"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("删除后应未命中: %v", err)
	}
	if err := s.Set(ctx, "k2", []byte("ok"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(s.expHeap) != 2 { // trigger + k2（short 已弹出）
		t.Fatalf("到期堆残留条目数异常: %d", len(s.expHeap))
	}
}

// 回归 P-09：WithMaxEntries 显式上限按 LRU 淘汰并优先清理过期项，默认 New() 仍无上限。
func TestMemoryMaxEntriesAndLRU(t *testing.T) {
	ctx := context.Background()
	s := NewWithOptions(WithMaxEntries(2))
	if err := s.Set(ctx, "a", []byte("1"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "b", []byte("2"), time.Minute); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if _, err := s.Get(ctx, "a"); err != nil { // 访问 a 使其成为最近使用
		t.Fatal(err)
	}
	if err := s.Set(ctx, "c", []byte("3"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "b"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("应淘汰最久未访问的 b: %v", err)
	}
	if _, err := s.Get(ctx, "a"); err != nil {
		t.Fatalf("a 不应被淘汰: %v", err)
	}
	if _, err := s.Get(ctx, "c"); err != nil {
		t.Fatalf("c 应存在: %v", err)
	}

	// 优先清理过期项而非淘汰有效项
	s2 := NewWithOptions(WithMaxEntries(2))
	if err := s2.Set(ctx, "exp", []byte("x"), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := s2.Set(ctx, "keep", []byte("k"), time.Minute); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if err := s2.Set(ctx, "new", []byte("n"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Get(ctx, "exp"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("过期项应优先清理: %v", err)
	}
	if _, err := s2.Get(ctx, "keep"); err != nil {
		t.Fatalf("有效项不应被淘汰: %v", err)
	}
	if _, err := s2.Get(ctx, "new"); err != nil {
		t.Fatalf("new 应存在: %v", err)
	}

	// 默认 New() 无上限
	s3 := New()
	for i := 0; i < 100; i++ {
		if err := s3.Set(ctx, fmt.Sprintf("k%d", i), []byte("v"), time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	s3.mu.RLock()
	n := len(s3.items)
	s3.mu.RUnlock()
	if n != 100 {
		t.Fatalf("默认应无容量上限: %d", n)
	}
}

// 回归 P-09：堆/索引/容量并发操作安全（-race）且上限生效。
func TestMemoryConcurrentHeapAndCapacity(t *testing.T) {
	ctx := context.Background()
	s := NewWithOptions(WithMaxEntries(32))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				key := fmt.Sprintf("k-%d", (g*31+i)%64)
				switch i % 5 {
				case 0:
					_ = s.Set(ctx, key, []byte("v"), time.Duration(1+i%5)*time.Millisecond)
				case 1:
					_, _ = s.Get(ctx, key)
				case 2:
					_, _ = s.Incr(ctx, key, 1)
				case 3:
					_, _ = s.Expire(ctx, key, time.Minute)
				case 4:
					_ = s.Delete(ctx, key)
				}
			}
		}(g)
	}
	wg.Wait()
	s.mu.RLock()
	n := len(s.items)
	s.mu.RUnlock()
	if n > 32 {
		t.Fatalf("maxEntries 上限失效: %d", n)
	}
}
