package queue_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/queue"
)

type deadlineRecordBackend struct {
	*fakeBackend
	completeDeadline atomic.Bool
	failDeadline     atomic.Bool
}

func (b *deadlineRecordBackend) Complete(ctx context.Context, id string) error {
	if _, ok := ctx.Deadline(); ok {
		b.completeDeadline.Store(true)
	}
	return b.fakeBackend.Complete(ctx, id)
}

func (b *deadlineRecordBackend) Fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if _, ok := ctx.Deadline(); ok {
		b.failDeadline.Store(true)
	}
	return b.fakeBackend.Fail(ctx, c, nextAttempt, runAt, lastErr)
}

// 回归 B-27：RunOnce 首轮不得等待首个 poll 周期（大 pollEvery 下立即认领处理）。
func TestRunOnceFirstRoundImmediate(t *testing.T) {
	fb := &fakeBackend{}
	b := &deadlineRecordBackend{fakeBackend: fb}
	setScript(fb, []*queue.Claimed{
		{ID: "immediate", Name: "okjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 1},
	})
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"okjob": func([]byte) (queue.Job, error) { return metricsOKJob{}, nil },
	}, queue.WithPollInterval(2*time.Second), queue.WithLease(time.Second),
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := w.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("RunOnce 不应等待首个 poll 周期: %v", elapsed)
	}
	complete, failed := fb.snapshot()
	if len(complete) != 1 || complete[0] != "immediate" || len(failed) != 0 {
		t.Fatalf("RunOnce 处理结果异常: complete=%v failed=%v", complete, failed)
	}
	if !b.completeDeadline.Load() {
		t.Fatal("complete 收尾 ctx 应带 5s 独立超时 deadline（B-13）")
	}

	// 空队列同样应立即返回，不等待 pollEvery
	fbEmpty := &fakeBackend{}
	wEmpty := queue.NewWorker(fbEmpty, queue.HandlerRegistry{},
		queue.WithPollInterval(2*time.Second), queue.WithLease(time.Second),
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	start = time.Now()
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if err := wEmpty.RunOnce(ctx2); err != nil {
		t.Fatalf("空队列 RunOnce: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("空队列 RunOnce 不应等待 poll 周期: %v", elapsed)
	}
}
