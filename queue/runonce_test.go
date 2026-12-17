package queue_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/baibanser/risego/queue"
)

// RunOnce 执行一轮认领/消费后返回，不等待 ctx 取消。
func TestWorkerRunOnce(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "r1", Name: "okjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 1},
	})
	var ran int
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"okjob": func([]byte) (queue.Job, error) {
			ran++
			return metricsOKJob{}, nil
		},
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second),
		queue.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.RunOnce(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnce: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunOnce 未在一轮后返回")
	}
	complete, failed := b.snapshot()
	if len(complete) != 1 || complete[0] != "r1" || len(failed) != 0 || ran != 1 {
		t.Fatalf("RunOnce 结果异常: complete=%v failed=%v ran=%d", complete, failed, ran)
	}
}
