package schedule_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/schedule"
)

// COR-02：任务忽略 ctx 取消时，Run 在宽限期 + 硬等待后返回而非永久阻塞。
func TestReviewCSPSchedulerShutdownTimeoutBounded(t *testing.T) {
	blocker := make(chan struct{})
	started := make(chan struct{})
	defer close(blocker)
	r := schedule.New().WithTickInterval(time.Second).WithShutdownTimeout(50 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "stubborn", Interval: time.Second,
		Fn: func(context.Context) error {
			close(started)
			<-blocker
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("任务未启动")
	}
	cancel()
	select {
	case err := <-done:
		// 预期在硬超时后返回 timeout 错误
		if err == nil {
			t.Fatal("忽略取消的任务应在硬超时后返回 timeout 错误")
		}
	case <-time.After(800 * time.Millisecond):
		t.Fatal("shutdownTimeout 后 Runner.Run 仍永久阻塞")
	}
}

// COR-03：RunOnce 任务 ctx 继承调用方取消，不再被 WithoutCancel 解耦。
func TestReviewCSPRunOncePropagatesCallerCancel(t *testing.T) {
	started := make(chan struct{})
	taskDone := make(chan error, 1)
	r := schedule.New().WithTickInterval(time.Hour).WithShutdownTimeout(300 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "once", Interval: time.Second,
		Fn: func(ctx context.Context) error {
			close(started)
			select {
			case <-ctx.Done():
				taskDone <- ctx.Err()
			case <-time.After(300 * time.Millisecond):
				taskDone <- nil
			}
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- r.RunOnce(ctx) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("RunOnce 未触发任务")
	}
	cancel()
	select {
	case err := <-taskDone:
		if err != context.Canceled {
			t.Fatalf("任务 ctx 应收到取消，实际 %v", err)
		}
	case <-time.After(150 * time.Millisecond):
		t.Fatal("取消 RunOnce 调用方 ctx 后任务未及时收到取消")
	}
	if err := <-runDone; err != nil {
		t.Fatalf("RunOnce 返回错误: %v", err)
	}
}
