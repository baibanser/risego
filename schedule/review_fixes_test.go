package schedule_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/schedule"
)

// 回归 B-27：RunOnce 立即以当前时间执行首轮，不等默认 1s ticker；已取消 ctx 不执行任务。
func TestScheduleRunOnceImmediate(t *testing.T) {
	var runs atomic.Int32
	r := schedule.New() // 默认 tick = 1s
	if err := r.Add(schedule.Task{
		Name: "once-immediate", Interval: time.Hour,
		Fn: func(context.Context) error { runs.Add(1); return nil },
	}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := r.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("RunOnce 不应等待首个 ticker（默认 1s）: %v", elapsed)
	}
	if runs.Load() != 1 {
		t.Fatalf("RunOnce 应立即执行一次任务，实际 %d", runs.Load())
	}

	var canceledRuns atomic.Int32
	r2 := schedule.New()
	if err := r2.Add(schedule.Task{
		Name: "once-canceled", Interval: time.Hour,
		Fn: func(context.Context) error { canceledRuns.Add(1); return nil },
	}); err != nil {
		t.Fatal(err)
	}
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if err := r2.RunOnce(cctx); err != nil {
		t.Fatalf("已取消 RunOnce 应返回 nil: %v", err)
	}
	if canceledRuns.Load() != 0 {
		t.Fatal("已取消的 RunOnce 不应执行任务")
	}
}
