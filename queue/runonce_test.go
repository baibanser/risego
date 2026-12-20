package queue_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/queue"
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

type claimErrBackend struct{ *fakeBackend }

func (c *claimErrBackend) Claim(context.Context, time.Duration) (*queue.Claimed, error) {
	return nil, errors.New("claim down")
}

type requeueErrBackend struct{ *fakeBackend }

func (r *requeueErrBackend) RequeueExpired(context.Context) (int64, error) {
	return 0, errors.New("requeue down")
}

func TestRunOnceReturnsBackendErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	w := queue.NewWorker(&claimErrBackend{fakeBackend: &fakeBackend{}}, queue.HandlerRegistry{}, queue.WithPollInterval(time.Millisecond))
	if err := w.RunOnce(ctx); err == nil || !strings.Contains(err.Error(), "claim down") {
		t.Fatalf("once 应返回 Claim 错误: %v", err)
	}
	w2 := queue.NewWorker(&requeueErrBackend{fakeBackend: &fakeBackend{}}, queue.HandlerRegistry{}, queue.WithPollInterval(time.Millisecond))
	if err := w2.RunOnce(ctx); err == nil || !strings.Contains(err.Error(), "requeue down") {
		t.Fatalf("once 应返回 RequeueExpired 错误: %v", err)
	}
}
