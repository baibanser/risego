package cache_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/cache/memory"
	"github.com/baibanser/risego/errs"
)

func newStore() *memory.Store { return memory.New() }

func TestKeyValidation(t *testing.T) {
	if _, err := cache.Key("user", "100", "v2"); err != nil {
		t.Fatalf("合法 Key 不应报错: %v", err)
	}
	for _, bad := range [][]string{
		{"user", "..", "x"},
		{"user", "a b"},
		{""},
		{"/abs"},
	} {
		if _, err := cache.Key(bad...); err == nil {
			t.Fatalf("非法 Key 段 %v 应报错", bad)
		}
	}
}

func TestGetSetAndMiss(t *testing.T) {
	store := newStore()
	ctx := context.Background()
	key := cache.MustKey("user", "100")
	if _, err := cache.Get[map[string]any](ctx, store, key); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("未命中应返回 errs.ErrMiss: %v", err)
	}
	if err := cache.Set(ctx, store, key, map[string]any{"name": "tom"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	v, err := cache.Get[map[string]any](ctx, store, key)
	if err != nil || v["name"] != "tom" {
		t.Fatalf("读回失败: %v %v", v, err)
	}
	// TTL 必须显式：0/负数（除 Forever）拒绝
	if err := store.Set(ctx, key, []byte("x"), 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("零 TTL 应拒绝（禁止默认永久）")
	}
	if err := store.Set(ctx, key, []byte("x"), cache.Forever); err != nil {
		t.Fatalf("Forever 应放行: %v", err)
	}
	if ok, _ := store.Exists(ctx, key); !ok {
		t.Fatal("Forever 键应存在")
	}
}

func TestIncrExpireDelete(t *testing.T) {
	store := newStore()
	ctx := context.Background()
	key := cache.MustKey("counter", "page")
	if n, _ := store.Incr(ctx, key, 1); n != 1 {
		t.Fatalf("Incr 应从 1 开始: %d", n)
	}
	if n, _ := store.Incr(ctx, key, 4); n != 5 {
		t.Fatalf("Incr 累加: %d", n)
	}
	if ok, _ := store.Expire(ctx, key, time.Hour); !ok {
		t.Fatal("Expire 应成功")
	}
	_ = store.Delete(ctx, key)
	if ok, _ := store.Exists(ctx, key); ok {
		t.Fatal("删除后应不存在")
	}
}

func TestRememberSingleflight(t *testing.T) {
	store := newStore()
	ctx := context.Background()
	key := cache.MustKey("report", "daily")
	var calls int
	var mu sync.Mutex
	fn := func(ctx context.Context) (map[string]any, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return map[string]any{"n": calls}, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := cache.Remember[map[string]any](ctx, store, key, time.Minute, fn)
			if err != nil || v["n"] == nil {
				t.Errorf("Remember 失败: %v", err)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("singleflight 应只调用一次 fn，实际 %d", calls)
	}
	// fn 错误不缓存
	_, err := cache.Remember[map[string]any](ctx, store, cache.MustKey("boom", "1"), time.Minute,
		func(ctx context.Context) (map[string]any, error) {
			return nil, errs.NewError("internal_error", "boom")
		})
	if err == nil {
		t.Fatal("fn 错误应向上返回")
	}
}

func TestLockMemory(t *testing.T) {
	store := newStore()
	ctx := context.Background()
	key := cache.MustKey("schedule", "nightly")
	release, err := cache.Lock(ctx, store, key, time.Hour)
	if err != nil {
		t.Fatalf("首持应成功: %v", err)
	}
	// 第二次获取 → conflict
	if _, err := cache.Lock(ctx, store, key, time.Hour); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("占用中应返回 conflict: %v", err)
	}
	release()
	// 释放后可再取
	release2, err := cache.Lock(ctx, store, key, time.Hour)
	if err != nil {
		t.Fatalf("释放后应可再取: %v", err)
	}
	release2()
	release2() // 幂等
}
