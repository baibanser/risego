package schedule_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schedule"
)

// 回归 B-07：停机时任务执行 ctx 不得随停机信号立即取消，Run 应等待在跑任务完成。
func TestScheduleGracefulDrainCompletesTask(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var canceled, completed atomic.Bool
	r := schedule.New().WithTickInterval(5 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "drain", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			close(started)
			select {
			case <-ctx.Done():
				canceled.Store(true)
				return ctx.Err()
			case <-release:
				completed.Store(true)
				return nil
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()
	<-started
	cancel() // 模拟停机

	select {
	case err := <-done:
		t.Fatalf("停机不应立即返回：需等待在跑任务（err=%v）", err)
	case <-time.After(60 * time.Millisecond):
	}
	if canceled.Load() {
		t.Fatal("停机宽限期内不应取消在跑任务 ctx")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("任务完成后 Run 未退出")
	}
	if !completed.Load() {
		t.Fatal("任务未正常完成")
	}
}

// 回归 B-07：超过停机宽限期后取消在跑任务 ctx 并等待其退出。
func TestScheduleShutdownTimeoutCancelsTask(t *testing.T) {
	started := make(chan struct{})
	ctxCanceled := make(chan struct{})
	r := schedule.New().
		WithTickInterval(5 * time.Millisecond).
		WithShutdownTimeout(40 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "stuck", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(ctxCanceled)
			return ctx.Err()
		},
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()
	<-started
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超过宽限期后 Run 未退出")
	}
	select {
	case <-ctxCanceled:
	case <-time.After(time.Second):
		t.Fatal("超时后任务 ctx 未被取消")
	}
}

// 回归 B-07：WithShutdownTimeout 非正值在启动校验返回 invalid_argument。
func TestWithShutdownTimeoutValidation(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		r := schedule.New().WithShutdownTimeout(d)
		if err := r.Run(context.Background()); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("Run WithShutdownTimeout(%v) = %v, want invalid_argument", d, err)
		}
		if err := r.RunOnce(context.Background()); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("RunOnce WithShutdownTimeout(%v) = %v, want invalid_argument", d, err)
		}
	}
}

// 回归 B-07：停机排空期间锁续期仍继续（ExtendLock 不受停机 ctx 取消影响）。
func TestScheduleDrainKeepsLockRenewal(t *testing.T) {
	locker := newFakeLocker()
	started := make(chan struct{})
	release := make(chan struct{})
	r := schedule.New().
		WithTickInterval(5 * time.Millisecond).
		WithLocker(locker).
		WithLockTTL(30 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "drain-lock", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			close(started)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()
	<-started
	time.Sleep(25 * time.Millisecond) // 至少发生一次续期
	cancel()
	before := locker.extends.Load()
	time.Sleep(80 * time.Millisecond) // 停机排空阶段跨多个 TTL/3 周期
	after := locker.extends.Load()
	if after <= before {
		t.Fatalf("停机排空期间锁续期应继续: before=%d after=%d", before, after)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未退出")
	}
}
