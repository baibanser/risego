package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWaitLockCanceledErrDiagnostic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitLockCanceledErr(ctx, time.Now().Add(-time.Millisecond))
	if err == nil {
		t.Fatal("期望错误")
	}
	if !strings.Contains(err.Error(), "等待迁移锁被取消") {
		t.Fatalf("缺少锁等待诊断: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应保留 context.Canceled cause: %v", err)
	}
}
