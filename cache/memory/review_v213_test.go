package memory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
)

// P3-D：memory 驱动锁最小 TTL 与 redis/database 统一（>=1ms）。
func TestReviewV213LockMinTTL(t *testing.T) {
	ctx := context.Background()
	s := memory.New()
	if _, _, err := s.AcquireLock(ctx, "v213-k", 500*time.Microsecond); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子毫秒锁 TTL 应 invalid_argument: %v", err)
	}
	token, ok, err := s.AcquireLock(ctx, "v213-k", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	if _, err := s.ExtendLock(ctx, "v213-k", token, 500*time.Microsecond); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子毫秒续期 TTL 应 invalid_argument: %v", err)
	}
	if _, err := cache.Lock(ctx, s, "v213-k2", 500*time.Microsecond); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("cache.Lock 子毫秒 TTL 应 invalid_argument: %v", err)
	}
}
