package redisbackend_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
	goredis "github.com/redis/go-redis/v9"
)

type redisStuckJob struct {
	started chan struct{}
}

func (redisStuckJob) Name() string { return "stuck_redis" }
func (j redisStuckJob) Handle(ctx context.Context) error {
	close(j.started)
	<-ctx.Done()
	return ctx.Err()
}

// RG20-042：Redis 驱动下停机宽限期满取消在途任务并立即重排（attempts+1，留待到期重投）。
func TestRedisWorkerShutdownTimeoutRequeuesInFlight(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{
		Name: "stuck_redis", Payload: []byte("{}"), RunAt: time.Now().UTC(),
		MaxAttempts: 3, TraceID: "tr-stuck",
	}); err != nil {
		t.Fatal(err)
	}
	job := redisStuckJob{started: make(chan struct{})}
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"stuck_redis": func([]byte) (queue.Job, error) { return job, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Minute),
		queue.WithShutdownTimeout(50*time.Millisecond))
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.Run(runCtx) }()
	select {
	case <-job.started:
	case <-time.After(2 * time.Second):
		t.Fatal("任务未开始")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, errs.ErrTimeout) {
			t.Fatalf("停机超时应返回 timeout 错误: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Worker 未退出")
	}
	if n := zcard(t, client, "rise:jobs:running"); n != 0 {
		t.Fatalf("停机超时后 running 应清空: %d", n)
	}
	if n := zcard(t, client, "rise:jobs:delayed"); n != 1 {
		t.Fatalf("停机超时任务应重排到 delayed（按 attempts 重排）: %d", n)
	}
	attempts, err := client.HGet(ctx, "rise:jobs:data", "1:attempts").Result()
	if err != nil || attempts != "1" {
		t.Fatalf("重排后 attempts 应为 1: %q %v", attempts, err)
	}
	// 将退避时间置为过去后重新认领：attempts=1、元数据保留。
	if err := client.ZAdd(ctx, "rise:jobs:delayed", goredis.Z{
		Score: float64(time.Now().Add(-time.Second).Unix()), Member: "1",
	}).Err(); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.Name != "stuck_redis" || c.Attempts != 1 || c.TraceID != "tr-stuck" || c.MaxAttempts != 3 {
		t.Fatalf("重投认领不符: %v %+v", err, c)
	}
}
