package mysql

import (
	"context"
	"testing"
	"time"
)

// v1.7.9：GET_LOCK 等待时间来自 ctx deadline（默认 30s，向上取整）。
func TestGetLockTimeoutSeconds(t *testing.T) {
	if got := getLockTimeoutSeconds(context.Background()); got != 30 {
		t.Fatalf("无 deadline 应默认 30s，得到 %d", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if got := getLockTimeoutSeconds(ctx); got != 2 {
		t.Fatalf("1500ms 应向上取整为 2s，得到 %d", got)
	}
	expired, c := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer c()
	if got := getLockTimeoutSeconds(expired); got != 1 {
		t.Fatalf("已过期应至少 1s，得到 %d", got)
	}
}
