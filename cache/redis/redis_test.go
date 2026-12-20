package redis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/v2/cache"
	redisdrv "github.com/baibanser/risego/v2/cache/redis"
	"github.com/baibanser/risego/v2/errs"
	goredis "github.com/redis/go-redis/v9"
)

func newRedis(t *testing.T) (cache.Store, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	var s cache.Store = redisdrv.New(client)
	return s, mr
}

func TestRedisCacheBasics(t *testing.T) {
	store, mr := newRedis(t)
	ctx := context.Background()
	key := cache.MustKey("user", "42")
	if _, err := cache.Get[map[string]any](ctx, store, key); !errors.Is(err, errs.ErrMiss) {
		t.Fatal("未命中应 ErrMiss")
	}
	if err := cache.Set(ctx, store, key, map[string]any{"name": "tom"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	v, err := cache.Get[map[string]any](ctx, store, key)
	if err != nil || v["name"] != "tom" {
		t.Fatalf("读回失败: %v %v", v, err)
	}
	if mr.TTL(key) <= 0 {
		t.Fatal("应设置 TTL")
	}
	if n, _ := store.Incr(ctx, cache.MustKey("n"), 5); n != 5 {
		t.Fatalf("Incr: %d", n)
	}
	// Forever 无 TTL
	if err := store.Set(ctx, key, []byte("x"), cache.Forever); err != nil {
		t.Fatal(err)
	}
	if mr.TTL(key) != 0 {
		t.Fatal("Forever 不应有过期")
	}
}

// 故障策略：报错而非静默。
func TestRedisFailureErrorsNotSilent(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	store := redisdrv.New(client)
	ctx := context.Background()
	// 关闭 miniredis 模拟故障
	mr.Close()
	if _, err := store.Get(ctx, "k"); err == nil || errors.Is(err, errs.ErrMiss) {
		t.Fatal("故障必须报错而非 ErrMiss/静默")
	}
	if err := store.Set(ctx, "k", []byte("v"), time.Minute); err == nil {
		t.Fatal("故障写入必须报错")
	}
	// Remember 在底层故障时必须向上报错，不得吞掉
	_, err := cache.Remember[string](ctx, store, "k", time.Minute,
		func(ctx context.Context) (string, error) { return "computed", nil })
	if err == nil {
		t.Fatal("Remember 在 Redis 故障时必须报错（文档 05 §2.2）")
	}
}

// TestRedisIncrTTLSemantics Q3：Incr 保留既有 TTL；过期后从 0 起算且新键无 TTL。
func TestRedisIncrTTLSemantics(t *testing.T) {
	store, mr := newRedis(t)
	ctx := context.Background()
	if err := store.Set(ctx, "c", []byte("5"), time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if n, err := store.Incr(ctx, "c", 1); err != nil || n != 6 {
		t.Fatalf("Incr=%d,%v want 6", n, err)
	}
	if mr.TTL("c") <= 0 {
		t.Fatal("Incr 应保留键既有 TTL")
	}
	mr.FastForward(2 * time.Minute) // 越过 TTL
	if n, err := store.Incr(ctx, "c", 2); err != nil || n != 2 {
		t.Fatalf("过期键 Incr=%d,%v want 2", n, err)
	}
	if mr.TTL("c") != 0 {
		t.Fatal("过期后 Incr 新建的键不应带 TTL")
	}
}

func TestRedisLock(t *testing.T) {
	store, _ := newRedis(t)
	ctx := context.Background()
	key := cache.MustKey("schedule", "nightly")
	ls := store.(cache.LockStore)
	release, err := cache.Lock(ctx, ls, key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// 他人释放 → conflict（Lua 校验持有者）
	if err := ls.ReleaseLock(ctx, key, "not-owner"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("非持有者释放必须拒绝: %v", err)
	}
	if _, err := cache.Lock(ctx, ls, key, time.Hour); !errors.Is(err, errs.ErrConflict) {
		t.Fatal("占用中获取必须 conflict")
	}
	release()
	if _, err := cache.Lock(ctx, ls, key, time.Hour); err != nil {
		t.Fatalf("释放后可再取: %v", err)
	}
}
