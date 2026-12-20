//go:build integration

package queue_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cli"
	"github.com/baibanser/risego/v2/queue"
)

type soakOKJob struct{}

func (soakOKJob) Name() string                 { return "soak_ok" }
func (soakOKJob) Handle(context.Context) error { return nil }

type soakFailJob struct{}

func (soakFailJob) Name() string                 { return "soak_fail" }
func (soakFailJob) Handle(context.Context) error { return errSoakFail }

var errSoakFail = &soakError{}

type soakError struct{}

func (*soakError) Error() string { return "soak fail" }

// 有限时长 soak：两个 Worker 实例并发消费混合任务（成功/终态失败），验证无丢失、
// 失败归档与队列清空，并验证 queue:work 经 CLI 可优雅停机。
func TestQueueSoakTwoWorkers(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	backend := queue.NewPostgresBackend(db)

	const okN, failN = 120, 15
	for i := 0; i < okN; i++ {
		if err := backend.Enqueue(ctx, queue.EnqueueSpec{
			Name: "soak_ok", Payload: []byte("{}"), RunAt: time.Now().UTC(), MaxAttempts: 1,
		}); err != nil {
			t.Fatalf("enqueue ok: %v", err)
		}
	}
	for i := 0; i < failN; i++ {
		if err := backend.Enqueue(ctx, queue.EnqueueSpec{
			Name: "soak_fail", Payload: []byte("{}"), RunAt: time.Now().UTC(), MaxAttempts: 1,
		}); err != nil {
			t.Fatalf("enqueue fail: %v", err)
		}
	}

	handlers := queue.HandlerRegistry{
		"soak_ok":   func([]byte) (queue.Job, error) { return soakOKJob{}, nil },
		"soak_fail": func([]byte) (queue.Job, error) { return soakFailJob{}, nil },
	}
	mkWorker := func() *queue.Worker {
		return queue.NewWorker(backend, handlers,
			queue.WithConcurrency(4), queue.WithPollInterval(5*time.Millisecond),
			queue.WithLease(10*time.Second), queue.WithShutdownTimeout(3*time.Second))
	}
	// 第二个 Worker 经 CLI queue:work 启动（覆盖 CLI 优雅停机路径）。
	app := risego.New()
	root := cli.NewRootCommand(cli.Options{App: app, Worker: mkWorker()})
	root.SetArgs([]string{"queue:work"})
	runCtx, cancel := context.WithCancel(ctx)
	cliDone := make(chan error, 1)
	go func() { cliDone <- root.ExecuteContext(runCtx) }()
	w := mkWorker()
	workerCtx, cancelWorker := context.WithCancel(ctx)
	wDone := make(chan error, 1)
	go func() { wDone <- w.Run(workerCtx) }()

	// 等待全部任务终态（成功完成 + 失败归档）。
	deadline := time.Now().Add(15 * time.Second)
	for {
		rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM "rise_jobs"`)
		if err != nil {
			t.Fatalf("count rise_jobs: %v", err)
		}
		pending := soakCount(rows)
		frows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM "rise_failed_jobs"`)
		if err != nil {
			t.Fatalf("count rise_failed_jobs: %v", err)
		}
		failed := soakCount(frows)
		if pending == 0 && failed == int64(failN) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("soak 超时: pending=%d failed=%d（期望 0/%d）", pending, failed, failN)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancelWorker()
	if err := <-wDone; err != nil {
		t.Fatalf("Worker 优雅停机: %v", err)
	}
	cancel()
	select {
	case err := <-cliDone:
		if err != nil {
			t.Fatalf("CLI queue:work 优雅停机: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CLI queue:work 未退出")
	}
}

// CLI queue:work --once 消费当前到期任务后退出（真实 PG）。
func TestQueueWorkOnceCLIWithPostgres(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	backend := queue.NewPostgresBackend(db)
	if err := backend.Enqueue(ctx, queue.EnqueueSpec{
		Name: "once_job", Payload: []byte("{}"), RunAt: time.Now().UTC(), MaxAttempts: 1,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	var ran atomic.Int32
	handlers := queue.HandlerRegistry{
		"once_job": func([]byte) (queue.Job, error) { return onceJob{ran: &ran}, nil },
	}
	w := queue.NewWorker(backend, handlers, queue.WithConcurrency(1),
		queue.WithPollInterval(5*time.Millisecond), queue.WithLease(5*time.Second))
	root := cli.NewRootCommand(cli.Options{App: risego.New(), Worker: w})
	root.SetArgs([]string{"queue:work", "--once"})
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("queue:work --once: %v", err)
	}
	if ran.Load() != 1 {
		t.Fatalf("--once 应处理 1 个到期任务，实际 %d", ran.Load())
	}
}

func soakCount(rows []map[string]any) int64 {
	if len(rows) == 0 {
		return 0
	}
	switch v := rows[0]["n"].(type) {
	case int64:
		return v
	case int32:
		return int64(v)
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

type onceJob struct{ ran *atomic.Int32 }

func (onceJob) Name() string                   { return "once_job" }
func (j onceJob) Handle(context.Context) error { j.ran.Add(1); return nil }
