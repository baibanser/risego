package cache_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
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

// ---- v1.6.1（ADR-024）：Remember 去重隔离 ----

type prefixedCodec struct{ prefix string }

func (c *prefixedCodec) Encode(v any) ([]byte, error) {
	return []byte(c.prefix + v.(string)), nil
}

func (c *prefixedCodec) Decode(data []byte, dst any) error {
	p, ok := dst.(*string)
	if !ok {
		return errors.New("prefixedCodec: dst 必须为 *string")
	}
	*p = strings.TrimPrefix(string(data), c.prefix)
	return nil
}

// blockingRemember 并发发起两路 Remember，每路 fn 进入时发 started 信号并等待 release；
// 若两路被错误去重，只会有一个 fn 进入，等待第二路信号会超时。
func blockingRemember(t *testing.T, runA, runB func(started chan<- struct{}, release <-chan struct{}) (any, error)) (any, any) {
	t.Helper()
	startedA := make(chan struct{}, 1)
	startedB := make(chan struct{}, 1)
	release := make(chan struct{})
	type result struct {
		v   any
		err error
	}
	resCh := make(chan result, 2)
	go func() {
		v, err := runA(startedA, release)
		resCh <- result{v, err}
	}()
	go func() {
		v, err := runB(startedB, release)
		resCh <- result{v, err}
	}()
	for _, ch := range []chan struct{}{startedA, startedB} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("等待两路计算超时（被错误地去重合并）")
		}
	}
	close(release)
	r1 := <-resCh
	r2 := <-resCh
	if r1.err != nil || r2.err != nil {
		t.Fatalf("Remember 失败: %v / %v", r1.err, r2.err)
	}
	return r1.v, r2.v
}

func TestRememberSameKeyDifferentStore(t *testing.T) {
	ctx := context.Background()
	s1, s2 := memory.New(), memory.New()
	key := cache.MustKey("iso", "store")
	var calls atomic.Int32
	v1, v2 := blockingRemember(t,
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[string](ctx, s1, key, time.Minute, func(context.Context) (string, error) {
				started <- struct{}{}
				<-release
				calls.Add(1)
				return "store-1", nil
			})
		},
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[string](ctx, s2, key, time.Minute, func(context.Context) (string, error) {
				started <- struct{}{}
				<-release
				calls.Add(1)
				return "store-2", nil
			})
		})
	if (v1 != "store-1" || v2 != "store-2") && (v1 != "store-2" || v2 != "store-1") {
		t.Fatalf("不同 Store 同 key 不应共享结果: %v / %v", v1, v2)
	}
	if calls.Load() != 2 {
		t.Fatalf("两路 Store 应各自计算一次: calls=%d", calls.Load())
	}
}

func TestRememberSameKeyDifferentType(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	key := cache.MustKey("iso", "type")
	v1, v2 := blockingRemember(t,
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[int](ctx, store, key, time.Minute, func(context.Context) (int, error) {
				started <- struct{}{}
				<-release
				return 42, nil
			})
		},
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[string](ctx, store, key, time.Minute, func(context.Context) (string, error) {
				started <- struct{}{}
				<-release
				return "text", nil
			})
		})
	if (v1 != 42 || v2 != "text") && (v1 != "text" || v2 != 42) {
		t.Fatalf("不同泛型类型同 key 不应共享结果: %v / %v", v1, v2)
	}
}

func TestRememberSameKeyDifferentCodec(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	key := cache.MustKey("iso", "codec")
	c1, c2 := &prefixedCodec{prefix: "A:"}, &prefixedCodec{prefix: "B:"}
	v1, v2 := blockingRemember(t,
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[string](ctx, store, key, time.Minute, func(context.Context) (string, error) {
				started <- struct{}{}
				<-release
				return "one", nil
			}, cache.WithCodec(c1))
		},
		func(started chan<- struct{}, release <-chan struct{}) (any, error) {
			return cache.Remember[string](ctx, store, key, time.Minute, func(context.Context) (string, error) {
				started <- struct{}{}
				<-release
				return "two", nil
			}, cache.WithCodec(c2))
		})
	if (v1 != "one" || v2 != "two") && (v1 != "two" || v2 != "one") {
		t.Fatalf("不同 Codec 同 key 不应共享结果: %v / %v", v1, v2)
	}
}

// v1.7.11 P1-02：loader panic 必须隔离为错误返回，不能终止进程或泄漏 flight。
func TestRememberLoaderPanicIsolated(t *testing.T) {
	ctx := context.Background()
	store := memory.New()
	key := cache.MustKey("panic", "loader")
	_, err := cache.Remember[string](ctx, store, key, time.Minute, func(context.Context) (string, error) {
		panic("boom in Remember loader")
	})
	if err == nil {
		t.Fatal("loader panic 应返回错误")
	}
	if !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("panic 应映射 internal_error: %v", err)
	}
	// panic 后 flight 必须清理，同 key 重试可正常计算并缓存。
	got, err := cache.Remember[string](ctx, store, key, time.Minute, func(context.Context) (string, error) {
		return "recovered", nil
	})
	if err != nil || got != "recovered" {
		t.Fatalf("panic 后同 key 重试应成功: got=%q err=%v", got, err)
	}
}
