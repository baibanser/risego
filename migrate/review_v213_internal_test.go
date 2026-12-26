package migrate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

func TestReviewV213LockErrorCodesAndStatuses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ee *errs.Error
	err := waitLockCanceledErr(ctx, time.Now())
	if !errors.As(err, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("取消应返回 client_closed/499，实际 %v", err)
	}
	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	err = waitLockCanceledErr(dctx, time.Now())
	if !errors.As(err, &ee) || ee.Code != "timeout" || ee.Status != 504 {
		t.Fatalf("超时应返回 timeout/504，实际 %v", err)
	}
	if !errors.As(lockTimeoutErr(time.Second), &ee) || ee.Status != 504 {
		t.Fatalf("lockTimeoutErr 应为 504，实际 %v", lockTimeoutErr(time.Second))
	}
}
