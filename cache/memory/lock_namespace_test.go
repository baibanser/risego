package memory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
)

func TestMemoryLockNamespaceIsolation(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	tok, ok, err := s.AcquireLock(ctx, "order-1", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: ok=%v err=%v", ok, err)
	}
	if err := s.Set(ctx, "lock:order-1", []byte("user"), time.Minute); err != nil {
		t.Fatalf("普通 lock: 键应允许: %v", err)
	}
	if err := s.Delete(ctx, "lock:order-1"); err != nil {
		t.Fatalf("删除普通 lock: 键: %v", err)
	}
	if _, ok2, err := s.AcquireLock(ctx, "order-1", time.Minute); err != nil || ok2 {
		t.Fatalf("锁应保持互斥: ok=%v err=%v", ok2, err)
	}
	reserved := "__risego:lock:order-1"
	if err := s.Set(ctx, reserved, []byte("x"), time.Minute); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Set 保留前缀应 invalid: %v", err)
	}
	if _, err := s.Get(ctx, reserved); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Get 保留前缀应 invalid: %v", err)
	}
	if err := s.Delete(ctx, reserved); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Delete 保留前缀应 invalid: %v", err)
	}
	if _, err := s.Exists(ctx, reserved); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Exists 保留前缀应 invalid: %v", err)
	}
	if _, err := s.Incr(ctx, reserved, 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Incr 保留前缀应 invalid: %v", err)
	}
	if _, err := s.Expire(ctx, reserved, time.Minute); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Expire 保留前缀应 invalid: %v", err)
	}
	if _, _, err := s.AcquireLock(ctx, reserved, time.Minute); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("锁 key 使用保留前缀应 invalid: %v", err)
	}
	if err := s.ReleaseLock(ctx, "order-1", tok); err != nil {
		t.Fatalf("释放锁: %v", err)
	}
}
