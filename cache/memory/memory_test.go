package memory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/cache/memory"
	"github.com/baibanser/risego/errs"
)

// TestMemoryExpireForever Q3：Expire(Forever) = 清除过期时间（永久语义），
// 且补齐与另两驱动一致的非法 TTL 校验。
func TestMemoryExpireForever(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	if err := s.Set(ctx, "k", []byte("v"), 1*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	ok, err := s.Expire(ctx, "k", cache.Forever)
	if err != nil || !ok {
		t.Fatalf("Expire(Forever): %v %v", err, ok)
	}
	time.Sleep(1100 * time.Millisecond) // 原 TTL 已过（TTL 1s，避免 CI 慢机器竞态）
	if _, err := s.Get(ctx, "k"); err != nil {
		t.Fatalf("Expire(Forever) 后键应存活: %v", err)
	}
}

func TestMemoryExpireInvalid(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	if err := s.Set(ctx, "k", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Expire(ctx, "k", -time.Hour); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("负 TTL 应报 ErrInvalid（修复前缺校验）: %v", err)
	}
	if _, err := s.Expire(ctx, "k", 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("零 TTL 应报 ErrInvalid: %v", err)
	}
}

// TestMemoryLockTTLValidation Q3：非法锁 TTL 显式拒绝（修复前 AfterFunc
// 立即触发，锁秒失效）。
func TestMemoryLockTTLValidation(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	if _, _, err := s.AcquireLock(ctx, "k", 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("零 TTL 应报 ErrInvalid: %v", err)
	}
	if _, _, err := s.AcquireLock(ctx, "k", -time.Second); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("负 TTL 应报 ErrInvalid: %v", err)
	}
}

// TestMemoryReleaseLockConflict Q3：ReleaseLock 语义与 Redis 驱动统一——
// 非持有者/已过期 → conflict（修复前静默 nil）。
func TestMemoryReleaseLockConflict(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	token, ok, err := s.AcquireLock(ctx, "k", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	if err := s.ReleaseLock(ctx, "k", "wrong-token"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误 token 应 conflict: %v", err)
	}
	if err := s.ReleaseLock(ctx, "k", token); err != nil {
		t.Fatalf("正确 token 释放: %v", err)
	}
	if err := s.ReleaseLock(ctx, "k", token); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复释放应 conflict: %v", err)
	}
}
