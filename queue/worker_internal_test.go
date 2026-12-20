package queue

import (
	"context"
	"testing"
	"time"
)

// RG20-042：workerDBContext 脱离父取消但保留已有共享预算 deadline（供批量重排使用）。
func TestWorkerDBContextPreservesDeadline(t *testing.T) {
	custom := time.Now().Add(40 * time.Millisecond)
	base, cancelBase := context.WithDeadline(context.Background(), custom)
	defer cancelBase()
	ctx, cancel := workerDBContext(base)
	defer cancel()
	dl, ok := ctx.Deadline()
	if !ok || !dl.Equal(custom) {
		t.Fatalf("应保留共享 deadline: got=%v ok=%v want=%v", dl, ok, custom)
	}
	// 脱离父取消：取消父 ctx 不应立即取消收尾 ctx（仍仅受 deadline 约束）。
	cancelBase()
	if ctx.Err() != nil {
		t.Fatalf("父 ctx 取消不应传播到收尾 ctx: %v", ctx.Err())
	}

	// 无 deadline 时回落独立 5s 预算。
	defCtx, cancelDef := workerDBContext(context.Background())
	defer cancelDef()
	defDL, ok := defCtx.Deadline()
	if !ok {
		t.Fatal("默认收尾 ctx 应带 5s deadline")
	}
	if remaining := time.Until(defDL); remaining < 4*time.Second || remaining > workerDBTimeout {
		t.Fatalf("默认预算应接近 5s，实际 %v", remaining)
	}
}
