package redis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/redis"
	"github.com/baibanser/risego/v2/errs"
	goredis "github.com/redis/go-redis/v9"
)

func newRedisForExpire(t *testing.T) (context.Context, *redis.Store, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return context.Background(), redis.New(client), mr
}

// TestRedisExpireForever Q3 回归：Expire(Forever) 必须是"清除过期 = 永久"，
// 修复前 -1 原样传 go-redis Expire → 键立即删除。
func TestRedisExpireForever(t *testing.T) {
	ctx, s, _ := newRedisForExpire(t)
	if err := s.Set(ctx, "k", []byte("v"), 1*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	ok, err := s.Expire(ctx, "k", cache.Forever)
	if err != nil || !ok {
		t.Fatalf("Expire(Forever): %v %v", err, ok)
	}
	time.Sleep(1100 * time.Millisecond) // 原 TTL 已过（TTL 1s，避免 CI 慢机器竞态）
	v, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Expire(Forever) 后键应存活: %v", err)
	}
	if string(v) != "v" {
		t.Fatalf("值不符: %q", v)
	}
}

func TestRedisExpireInvalid(t *testing.T) {
	ctx, s, _ := newRedisForExpire(t)
	if err := s.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Expire(ctx, "k", -time.Hour); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("负 TTL 应报 ErrInvalid: %v", err)
	}
	if _, err := s.Expire(ctx, "k", 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("零 TTL 应报 ErrInvalid: %v", err)
	}
}

// TestRedisReleaseLockConflict 既有语义守护：非持有者释放 → conflict。
func TestRedisReleaseLockConflict(t *testing.T) {
	ctx, s, _ := newRedisForExpire(t)
	token, ok, err := s.AcquireLock(ctx, "k", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	if err := s.ReleaseLock(ctx, "k", "wrong"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误 token 应 conflict: %v", err)
	}
	if err := s.ReleaseLock(ctx, "k", token); err != nil {
		t.Fatalf("正确 token 释放: %v", err)
	}
}

// v1.7.7 P1-06：Redis 锁 TTL 非法（0/负数/子毫秒）必须报 invalid_argument，
// 不得创建永不过期锁或在续期失败时删除锁。
func TestRedisLockInvalidTTL(t *testing.T) {
	ctx, s, mr := newRedisForExpire(t)
	for _, ttl := range []time.Duration{0, -time.Second, time.Microsecond} {
		if _, ok, err := s.AcquireLock(ctx, "k", ttl); ok || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("AcquireLock(ttl=%v) 应 invalid_argument, ok=%v err=%v", ttl, ok, err)
		}
		if mr.Exists("__risego:lock:k") {
			t.Fatalf("非法 TTL 不得创建锁: %v", ttl)
		}
	}
	token, ok, err := s.AcquireLock(ctx, "k", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	for _, ttl := range []time.Duration{0, -time.Second, time.Microsecond} {
		got, err := s.ExtendLock(ctx, "k", token, ttl)
		if got || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("ExtendLock(ttl=%v) 应 invalid_argument, got=%v err=%v", ttl, got, err)
		}
		if !mr.Exists("__risego:lock:k") {
			t.Fatalf("非法续期不得删除锁: %v", ttl)
		}
	}
	if got, err := s.ExtendLock(ctx, "k", token, 2*time.Minute); err != nil || !got {
		t.Fatalf("合法续期应成功: %v %v", err, got)
	}
}
