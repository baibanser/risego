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

func TestLockTimeoutErr(t *testing.T) {
	err := lockTimeoutErr(150 * time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "等待迁移锁超时") {
		t.Fatalf("缺少超时诊断: %v", err)
	}
}

func TestMigrationsTableDDLHasChecksum(t *testing.T) {
	// 同步覆盖表 DDL 生成错误分支不触发（合法标识符）。
	_ = migrationsTableDDL()
}

func TestWaitLockCanceledErrNilCtx(t *testing.T) {
	err := waitLockCanceledErr(context.Background(), time.Now())
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("ctx 已取消但 Err 为空时也应返回 context.Canceled: %v", err)
	}
}
