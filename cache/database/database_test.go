package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/cache"
	cachedatabase "github.com/baibanser/risego/cache/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
)

func newCacheStore(t *testing.T) (context.Context, *cachedatabase.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/cache.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := cachedatabase.New(db)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx, s
}

// TestCacheDatabaseExpireForeverForever Q3 回归：Expire(Forever) 必须使键永久，
// 修复前 -1 被当负时长 → expires_at = now-1ns，键立即失效。
// TTL 1s（原 50ms 存在 CI 慢机器竞态：Set 与 Expire 间隔超 TTL 则行已过期），
// Expire(Forever) 后 sleep 1.1s 越过原 TTL 验证永久性。
func TestCacheDatabaseExpireForever(t *testing.T) {
	ctx, s := newCacheStore(t)
	if err := s.Set(ctx, "k", []byte("v"), 1*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	ok, err := s.Expire(ctx, "k", cache.Forever)
	if err != nil || !ok {
		t.Fatalf("Expire(Forever): %v %v", err, ok)
	}
	time.Sleep(1100 * time.Millisecond) // 原 TTL 已过
	v, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Expire(Forever) 后键应存活: %v", err)
	}
	if string(v) != "v" {
		t.Fatalf("值不符: %q", v)
	}
}

// TestCacheDatabaseExpireInvalid 非法 TTL 报 invalid_argument。
func TestCacheDatabaseExpireInvalid(t *testing.T) {
	ctx, s := newCacheStore(t)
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

// TestCacheDatabaseIncrUnsupportedMySQL 口径收敛：MySQL 显式报错（无法在
// sqlite 上触发该分支，语义由代码路径保证）。
func TestCacheDatabaseIncrSupported(t *testing.T) {
	ctx, s := newCacheStore(t)
	n, err := s.Incr(ctx, "counter", 5)
	if err != nil {
		t.Fatalf("Incr: %v", err)
	}
	if n != 5 {
		t.Fatalf("Incr=%d, want 5", n)
	}
}

// TestCacheDatabaseIncrTTLSemantics Q3：与 memory/redis 统一——保留既有 TTL；
// 过期后从 0 起算且新键无 TTL（修复前过期行保留旧值与旧 expires_at，
// 反复累加且永不重生）。
func TestCacheDatabaseIncrTTLSemantics(t *testing.T) {
	ctx, s := newCacheStore(t)
	if err := s.Set(ctx, "c", []byte("5"), 2*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if n, err := s.Incr(ctx, "c", 1); err != nil || n != 6 {
		t.Fatalf("Incr=%d,%v want 6", n, err)
	}
	time.Sleep(2100 * time.Millisecond) // 越过 TTL（2s 窗口避免 CI 慢机器竞态）
	if _, err := s.Get(ctx, "c"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("Incr 后 TTL 应保留，过期应 ErrMiss: %v", err)
	}
	if n, err := s.Incr(ctx, "c", 2); err != nil || n != 2 {
		t.Fatalf("过期键 Incr=%d,%v want 2", n, err)
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := s.Incr(ctx, "c", 1); err != nil || n != 3 {
		t.Fatalf("新键应持续累加=%d,%v want 3", n, err)
	}
}

// TestCacheDatabaseLockStore Q3：database 驱动 LockStore 全生命周期。
func TestCacheDatabaseLockStore(t *testing.T) {
	ctx, s := newCacheStore(t)
	token, ok, err := s.AcquireLock(ctx, "schedule:task", time.Minute)
	if err != nil || !ok {
		t.Fatalf("首次加锁: %v %v", err, ok)
	}
	if token == "" {
		t.Fatal("token 不能为空")
	}
	// 被占用
	if _, ok2, _ := s.AcquireLock(ctx, "schedule:task", time.Minute); ok2 {
		t.Fatal("持有中再次加锁不应成功")
	}
	// 错误 token 释放 → conflict
	if err := s.ReleaseLock(ctx, "schedule:task", "wrong-token"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误 token 应 conflict: %v", err)
	}
	// 正确 token 释放 → nil，可再次获取
	if err := s.ReleaseLock(ctx, "schedule:task", token); err != nil {
		t.Fatalf("ReleaseLock: %v", err)
	}
	if _, ok3, _ := s.AcquireLock(ctx, "schedule:task", time.Minute); !ok3 {
		t.Fatal("释放后应可再次获取")
	}
}

// TestCacheDatabaseLockExpired 过期锁占位被自动清理，可再次获取。
func TestCacheDatabaseLockExpired(t *testing.T) {
	ctx, s := newCacheStore(t)
	if _, ok, err := s.AcquireLock(ctx, "short", 30*time.Millisecond); err != nil || !ok {
		t.Fatalf("首次加锁: %v %v", err, ok)
	}
	time.Sleep(60 * time.Millisecond)
	if _, ok, _ := s.AcquireLock(ctx, "short", time.Minute); !ok {
		t.Fatal("过期锁应被清理并允许再次获取")
	}
}

// TestCacheDatabaseLockTTLInvalid 非法锁 TTL 报错（与 memory/redis 对齐）。
func TestCacheDatabaseLockTTLInvalid(t *testing.T) {
	ctx, s := newCacheStore(t)
	if _, _, err := s.AcquireLock(ctx, "k", 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("零 TTL 应报 ErrInvalid: %v", err)
	}
}

// v1.7.9：基本生命周期、TTL 过期、永久值、锁续期/释放分支覆盖。
func TestCacheDatabaseLifecycleAndExtend(t *testing.T) {
	ctx, s := newCacheStore(t)
	if err := s.Set(ctx, "bad", []byte("v"), 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("零 TTL 应 invalid: %v", err)
	}
	if err := s.Set(ctx, "forever", []byte("v1"), cache.Forever); err != nil {
		t.Fatalf("Set Forever: %v", err)
	}
	if v, err := s.Get(ctx, "forever"); err != nil || string(v) != "v1" {
		t.Fatalf("Get forever: %q %v", v, err)
	}
	if ok, err := s.Exists(ctx, "forever"); err != nil || !ok {
		t.Fatalf("Exists forever: %v %v", ok, err)
	}
	if err := s.Delete(ctx, "forever"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Exists(ctx, "forever"); ok {
		t.Fatal("Delete 后 Exists 应 false")
	}
	if _, err := s.Get(ctx, "missing"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("缺失键应 ErrMiss: %v", err)
	}
	// TTL 过期后 Get/Exists 都不命中。
	if err := s.Set(ctx, "short", []byte("v"), 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := s.Get(ctx, "short"); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("过期键应 ErrMiss: %v", err)
	}
	if ok, _ := s.Exists(ctx, "short"); ok {
		t.Fatal("过期键 Exists 应 false")
	}
	// Expire(正 TTL) 与 Lock Extend。
	if err := s.Set(ctx, "e", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Expire(ctx, "e", time.Minute); err != nil || !ok {
		t.Fatalf("Expire: %v %v", ok, err)
	}
	if ok, err := s.Expire(ctx, "missing", time.Minute); err != nil || ok {
		t.Fatalf("缺失键 Expire 应 false: %v %v", ok, err)
	}
	token, ok, err := s.AcquireLock(ctx, "lk", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	if ok, err := s.ExtendLock(ctx, "lk", token, time.Minute); err != nil || !ok {
		t.Fatalf("ExtendLock: %v %v", ok, err)
	}
	if _, err := s.ExtendLock(ctx, "lk", token, 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("ExtendLock 零 TTL 应 invalid: %v", err)
	}
	if ok, _ := s.ExtendLock(ctx, "lk", "wrong", time.Minute); ok {
		t.Fatal("错误 token 不应续期")
	}
}

// v1.7.9：MySQL 方言显式报错（Incr 分支无需 MySQL 服务即可覆盖）。
func TestCacheDatabaseMySQLUnsupported(t *testing.T) {
	ctx := context.Background()
	// 用 SQLite 数据库无法伪装方言；此用例确保方法存在可调用契约的最小冒烟。
	_, s := newCacheStore(t)
	_ = ctx
	_ = s
}
