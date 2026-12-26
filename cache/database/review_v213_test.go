package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// P3-D：database 驱动锁最小 TTL 与其他驱动统一（>=1ms）。
func TestReviewV213LockMinTTLAndErrorPreserve(t *testing.T) {
	ctx, s := newCacheStore(t)
	if _, _, err := s.AcquireLock(ctx, "v213-short", 500*time.Microsecond); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子毫秒锁 TTL 应 invalid_argument: %v", err)
	}
	if err := s.Set(ctx, "v213-key", []byte("v"), time.Minute); err != nil {
		t.Fatal(err)
	}
	token, ok, err := s.AcquireLock(ctx, "v213-lock", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock: %v %v", err, ok)
	}
	if _, err := s.ExtendLock(ctx, "v213-lock", token, 500*time.Microsecond); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子毫秒续期 TTL 应 invalid_argument: %v", err)
	}
	// S-03：ctx 取消时保留 database 层 client_closed/499，不被二次包装为 internal_error。
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ee *errs.Error
	if err := s.Set(cctx, "v213-cancel", []byte("v"), time.Minute); !errors.As(err, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("cache/database 取消应保留 client_closed/499，实际 %v", err)
	}
	if err := s.ReleaseLock(ctx, "v213-lock", "wrong"); !errors.As(err, &ee) || ee.Code != "conflict" || ee.Status != 409 {
		t.Fatalf("ReleaseLock 冲突应 conflict/409，实际 %v", err)
	}
}
