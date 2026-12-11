//go:build integration

// Queue 与事务后事件的 PG 集成测试（文档 05 §2：至少一次语义、优雅停机）。
// 运行方式同 database 包集成测试。
package queue_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/event"
	"github.com/baibanser/risego/queue"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	qOnce sync.Once
	qDB   *database.DB
	qErr  error
)

func qTestDB(t *testing.T) *database.DB {
	t.Helper()
	qOnce.Do(func() {
		ctx := context.Background()
		if dsn := os.Getenv("RISEGO_TEST_PG_DSN"); dsn != "" {
			pool, err := database.Open(ctx, database.Options{DSN: dsn})
			qDB, qErr = database.New(pool), err
			return
		}
		ctr, err := tcpg.Run(ctx, "postgres:16-alpine",
			tcpg.WithDatabase("risego"), tcpg.WithUsername("risego"), tcpg.WithPassword("risego"))
		if err != nil {
			qErr = err
			return
		}
		t.Cleanup(func() { _ = ctr.Terminate(ctx) })
		dsn, _ := ctr.ConnectionString(ctx, "sslmode=disable")
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		qDB, qErr = database.New(pool), err
	})
	if qErr != nil {
		t.Skipf("PG 集成环境不可用: %v", qErr)
	}
	return qDB
}

func qReset(t *testing.T, db *database.DB) {
	t.Helper()
	if err := queue.EnsureTables(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{`DELETE FROM "rise_jobs"`, `DELETE FROM "rise_failed_jobs"`} {
		if _, err := db.Raw(context.Background(), ddl); err != nil {
			t.Fatal(err)
		}
	}
}

// ---- 测试任务 ----

type countedJob struct {
	Name_   string `json:"name_"`
	Counter *atomic.Int64
	Fail    bool
}

func (j *countedJob) Name() string { return j.Name_ }
func (j *countedJob) Handle(ctx context.Context) error {
	j.Counter.Add(1)
	if j.Fail {
		return errors.New("boom")
	}
	return nil
}

// 至少一次语义：投递 → worker 处理 → 行删除。
func TestPGQueueProcessAndComplete(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	var counter atomic.Int64
	handlers := queue.HandlerRegistry{
		"counted": func(payload []byte) (queue.Job, error) {
			j := &countedJob{Counter: &counter}
			_ = payload
			return j, nil
		},
	}
	if err := queue.DispatchDB(ctx, db, &countedJob{Name_: "counted", Counter: &counter}); err != nil {
		t.Fatal(err)
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithConcurrency(2), queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = w.Run(runCtx)
	cancel()
	if counter.Load() != 1 {
		t.Fatalf("任务应恰好处理一次: %d", counter.Load())
	}
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("完成后任务行应删除: %d", n)
	}
}

// 重试 → rise_failed_jobs（至少一次 + 指数退避路径）。
func TestPGQueueRetryThenFailed(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	var attempts atomic.Int64
	handlers := queue.HandlerRegistry{
		"failing": func(payload []byte) (queue.Job, error) {
			return &failingJob{attempts: &attempts}, nil
		},
	}
	if err := queue.DispatchDB(ctx, db, &failingJob{attempts: &attempts}, queue.MaxAttempts(2)); err != nil {
		t.Fatal(err)
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	_ = w.Run(runCtx)
	cancel()
	if attempts.Load() != 2 {
		t.Fatalf("应尝试 2 次（重试一次后入档）: %d", attempts.Load())
	}
	failed, err := db.QueryRaw(ctx, `SELECT name, error FROM "rise_failed_jobs"`)
	if err != nil || len(failed) != 1 {
		t.Fatalf("应入档失败任务: %v %+v", err, failed)
	}
}

type failingJob struct{ attempts *atomic.Int64 }

func (j *failingJob) Name() string { return "failing" }
func (j *failingJob) Handle(ctx context.Context) error {
	j.attempts.Add(1)
	return errors.New("boom")
}

// 唯一任务：重复投递被去重。
func TestPGQueueUniqueDedup(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	job := &plainJob{name: "unique-job"}
	for i := 0; i < 3; i++ {
		if err := queue.DispatchDB(ctx, db, job, queue.Unique("email:100")); err != nil {
			t.Fatal(err)
		}
	}
	// 修复既有测试缺陷：原用 Sum(id) 当计数（单行时返回自增值恒 ≠1）
	n, err := db.Table("rise_jobs").Where("name", "unique-job").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("唯一任务应只投递一次: %d", n)
	}
}

type plainJob struct{ name string }

func (j *plainJob) Name() string                     { return j.name }
func (j *plainJob) Handle(ctx context.Context) error { return nil }

// 延迟投递：run_at 未到不被认领。
func TestPGQueueDelay(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	var ran atomic.Int64
	handlers := queue.HandlerRegistry{
		"delayed": func(payload []byte) (queue.Job, error) {
			return &countingJob{ran: &ran}, nil
		},
	}
	if err := queue.DispatchDB(ctx, db, &countingJob{ran: &ran}, queue.Delay(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	_ = w.Run(runCtx)
	cancel()
	if ran.Load() != 0 {
		t.Fatal("延迟期内不得执行")
	}
	runCtx2, cancel2 := context.WithTimeout(ctx, 5*time.Second)
	_ = w.Run(runCtx2)
	cancel2()
	if ran.Load() != 1 {
		t.Fatalf("延迟到期后应执行: %d", ran.Load())
	}
}

type countingJob struct{ ran *atomic.Int64 }

func (j *countingJob) Name() string                     { return "delayed" }
func (j *countingJob) Handle(ctx context.Context) error { j.ran.Add(1); return nil }

// 租约重投：模拟 worker 崩溃（running + 租约过期）→ 任务重投至少一次。
func TestPGQueueLeaseRequeueAfterCrash(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if _, err := db.Raw(ctx, `INSERT INTO "rise_jobs" (name, payload, status, claimed_at, lease_until)
VALUES ('crashed', '{}', 'running', now() - interval '10 minutes', now() - interval '5 minutes')`); err != nil {
		t.Fatal(err)
	}
	var ran atomic.Int64
	handlers := queue.HandlerRegistry{
		"crashed": func(payload []byte) (queue.Job, error) {
			return &countingJob{ran: &ran}, nil
		},
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = w.Run(runCtx)
	cancel()
	if ran.Load() != 1 {
		t.Fatalf("租约过期任务必须重投（至少一次）: %d", ran.Load())
	}
}

// 优雅停机：ctx 取消后 worker 停止取新任务并返回。
func TestPGQueueGracefulShutdown(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	w := queue.NewWorker(queue.NewPostgresBackend(db), queue.HandlerRegistry{}, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- w.Run(runCtx) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("优雅停机不应返回错误: %v", err)
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("停机过慢")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker 未在取消后退出")
	}
}

// ADR-003：事务后事件——提交后派发、回滚不派发。
func TestPGDispatchAfterCommit(t *testing.T) {
	db := qTestDB(t)
	ctx := context.Background()
	bus := event.NewBus()
	var committed, rolled atomic.Int64
	event.Subscribe[txEvent](bus, func(ctx context.Context, e txEvent) error {
		if e.OK {
			committed.Add(1)
		} else {
			rolled.Add(1)
		}
		return nil
	})
	// 提交路径
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return event.DispatchAfterCommit(ctx, tx, bus, txEvent{OK: true})
	})
	time.Sleep(100 * time.Millisecond)
	if committed.Load() != 1 {
		t.Fatalf("提交后事件应派发: %d", committed.Load())
	}
	// 回滚路径
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_ = event.DispatchAfterCommit(ctx, tx, bus, txEvent{})
		return errs.NewError("conflict", "触发回滚")
	})
	time.Sleep(100 * time.Millisecond)
	if rolled.Load() != 0 {
		t.Fatalf("回滚事务的事件不得派发: %d", rolled.Load())
	}
}

type txEvent struct{ OK bool }
