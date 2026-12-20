package memory_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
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

// TestMemoryIncrPreservesTTL Q3：Incr 保留既有 TTL（对齐 Redis INCRBY）；
// 键过期后从 0 起算且新键无 TTL。修复前每次 Incr 都重建 memItem，TTL 被丢弃。
func TestMemoryIncrPreservesTTL(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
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
	// 过期键：从 0 起算，新键无 TTL
	if n, err := s.Incr(ctx, "c", 2); err != nil || n != 2 {
		t.Fatalf("过期键 Incr=%d,%v want 2", n, err)
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := s.Incr(ctx, "c", 1); err != nil || n != 3 {
		t.Fatalf("新键应持续累加=%d,%v want 3", n, err)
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

// v1.6.1（ADR-024）：非法存量值 Incr 应报错（对齐 Redis INCR），不再静默当 0。
func TestMemoryIncrInvalidValueErrors(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	if err := s.Set(ctx, "bad", []byte("not-a-number"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Incr(ctx, "bad", 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法存量值 Incr 应报 invalid_argument: %v", err)
	}
}

// v1.7.7 P1-07：同一键并发 Get/Exists/Incr/Expire/Set 在 -race 下无数据竞争。
func TestMemoryConcurrentAccessNoRace(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				switch (g + i) % 5 {
				case 0:
					_ = s.Set(ctx, "hot", []byte("1"), time.Minute)
				case 1:
					_, _ = s.Get(ctx, "hot")
				case 2:
					_, _ = s.Incr(ctx, "hot", 1)
				case 3:
					_, _ = s.Expire(ctx, "hot", time.Minute)
				case 4:
					_, _ = s.Exists(ctx, "hot")
				}
			}
		}(g)
	}
	wg.Wait()
}
