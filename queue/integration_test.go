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

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/event"
	"github.com/baibanser/risego/v2/queue"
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
		dsn := os.Getenv("RISEGO_TEST_PG_DSN")
		if dsn == "" {
			qErr = errors.New("未设置 RISEGO_TEST_PG_DSN")
			return
		}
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

// ---- v1.4.0 D：DispatchTx 事务内投递（ADR-018）----

// TestPGDispatchTxCommit 事务内 DispatchTx 与业务写同事务原子提交：
// 提交后 worker 能 Claim 并处理（至少一次闭环）。
// 注意：PG service 在同 job 的 race 步骤间复用——probe 表先 DROP 清态
// （此前遗留行导致第二步 Count=2 误报）。
func TestPGDispatchTxCommit(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	if _, err := db.Raw(ctx, `DROP TABLE IF EXISTS "rise_jobs_probe"`); err != nil {
		t.Fatal(err)
	}

	var counter atomic.Int64
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		// 模拟业务写（与任务同事务）
		if _, err := tx.Raw(ctx, `CREATE TABLE IF NOT EXISTS "rise_jobs_probe" (id INTEGER)`); err != nil {
			return err
		}
		if _, err := tx.Table("rise_jobs_probe").Insert(ctx, map[string]any{"id": 1}); err != nil {
			return err
		}
		return queue.DispatchTx(ctx, tx, &countedJob{Name_: "tx-counted", Counter: &counter})
	}); err != nil {
		t.Fatalf("事务提交: %v", err)
	}

	handlers := queue.HandlerRegistry{
		"tx-counted": func(payload []byte) (queue.Job, error) {
			return &countedJob{Counter: &counter}, nil
		},
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = w.Run(runCtx)
	cancel()
	if counter.Load() != 1 {
		t.Fatalf("提交后任务应被 worker 处理一次: %d", counter.Load())
	}
	// 同事务的业务写也应已提交
	n, err := db.Table("rise_jobs_probe").Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("业务写应随事务提交: %d %v", n, err)
	}
}

// TestPGDispatchTxRollback 业务回滚 → 任务回滚（Transactional Outbox 核心）。
func TestPGDispatchTxRollback(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	rollbackErr := errs.NewError("conflict", "触发回滚")
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if err := queue.DispatchTx(ctx, tx, noopJob{}); err != nil {
			return err
		}
		return rollbackErr // 回滚 → 任务行一并回滚
	})
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("回滚后任务行应不存在: %d", n)
	}
}

// TestPGDispatchTxUniqueConflict 唯一任务：事务内同 key 两次 → DO NOTHING
// 不报错，提交后仅一行。
func TestPGDispatchTxUniqueConflict(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if err := queue.DispatchTx(ctx, tx, noopJob{}, queue.Unique("tx-uniq")); err != nil {
			return err
		}
		// 同 key 二次投递：ON CONFLICT DO NOTHING → 不报错
		return queue.DispatchTx(ctx, tx, noopJob{}, queue.Unique("tx-uniq"))
	}); err != nil {
		t.Fatalf("唯一冲突应静默: %v", err)
	}
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("唯一冲突后应仅一行: %d", n)
	}
}

// TestPGDispatchTxTrace v1.4.0 E2：WithTraceID → DispatchTx → 提交 →
// worker Claim → Handle 的 ctx 注入 trace（TraceIDFrom 同值，贯穿闭环）。
func TestPGDispatchTxTrace(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()

	var seenTrace atomic.Value
	seenTrace.Store("")
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return queue.DispatchTx(ctx, tx, noopJob{}, queue.WithTraceID("trace-e2e-42"))
	}); err != nil {
		t.Fatalf("DispatchTx: %v", err)
	}

	// 贯穿终点：Handle 收到的 ctx 由 worker 注入——须在 Handle 内读取
	// （此前误读 handler 构建时捕获的外层 ctx，导致断言空值）
	handlers := queue.HandlerRegistry{
		"noop": func(payload []byte) (queue.Job, error) {
			return &traceCaptureJob{seen: &seenTrace}, nil
		},
	}
	w := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithPollInterval(50*time.Millisecond))
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_ = w.Run(runCtx)
	cancel()

	if got := seenTrace.Load().(string); got != "trace-e2e-42" {
		t.Fatalf("Handle ctx TraceID=%q, want trace-e2e-42", got)
	}
}

// traceCaptureJob 在 Handle 内捕获 job ctx 的 trace id（E2 贯穿断言用）。
type traceCaptureJob struct {
	seen *atomic.Value
}

func (j *traceCaptureJob) Name() string { return "noop" }

func (j *traceCaptureJob) Handle(ctx context.Context) error {
	if tid, ok := queue.TraceIDFrom(ctx); ok {
		j.seen.Store(tid)
	}
	return nil
}

// ---- v1.6.1（ADR-024）：PG 租约所有权与过期尝试次数 ----

// 旧 Worker 的 CompleteClaimed/FailClaimed 不得删除/修改新租约任务。
func TestPGQueueFencedStaleClaim(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if err := queue.DispatchDB(ctx, db, &countedJob{Name_: "fenced", Counter: new(atomic.Int64)}); err != nil {
		t.Fatal(err)
	}
	b := queue.NewPostgresBackend(db)
	oldClaim, err := b.Claim(ctx, time.Minute)
	if err != nil || oldClaim == nil || oldClaim.ClaimToken == "" {
		t.Fatalf("Claim: %v %+v", err, oldClaim)
	}
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, oldClaim.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 1 {
		t.Fatalf("RequeueExpired=%d,%v want 1,nil", n, err)
	}
	newClaim, err := b.Claim(ctx, time.Minute)
	if err != nil || newClaim == nil {
		t.Fatalf("重投后 Claim: %v %v", err, newClaim)
	}
	if newClaim.ClaimToken == oldClaim.ClaimToken {
		t.Fatal("重新认领必须生成新 token")
	}
	if err := b.CompleteClaimed(ctx, *oldClaim); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token Complete 应 conflict: %v", err)
	}
	if err := b.FailClaimed(ctx, *oldClaim, 1, time.Now(), "old"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token Fail 应 conflict: %v", err)
	}
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("旧 Worker 操作后任务数=%d, err=%v; want 1", n, err)
	}
	nf, err := db.Table("rise_failed_jobs").Count(ctx)
	if err != nil || nf != 0 {
		t.Fatalf("旧 Worker Fail 不应归档，failed=%d err=%v", nf, err)
	}
	if err := b.CompleteClaimed(ctx, *newClaim); err != nil {
		t.Fatalf("新 token Complete 应成功: %v", err)
	}
	n, err = db.Table("rise_jobs").Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("完成后任务数=%d err=%v", n, err)
	}
}

// 租约过期累计 attempts；达到 max_attempts 后进入失败归档。
func TestPGQueueLeaseExpiryAttemptsArchive(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if _, err := db.Raw(ctx, `INSERT INTO "rise_jobs" (name, payload, max_attempts)
VALUES ('poison', '{}', 2)`); err != nil {
		t.Fatal(err)
	}
	b := queue.NewPostgresBackend(db)
	c1, err := b.Claim(ctx, time.Minute)
	if err != nil || c1 == nil || c1.Attempts != 0 {
		t.Fatalf("Claim#1: %v %+v", err, c1)
	}
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, c1.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 1 {
		t.Fatalf("RequeueExpired#1=%d,%v want 1", n, err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil || c2.Attempts != 1 {
		t.Fatalf("Claim#2: %v %+v (attempts want 1)", err, c2)
	}
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, c2.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 0 {
		t.Fatalf("RequeueExpired#2=%d,%v want 0（达到上限归档）", n, err)
	}
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("毒任务应归档删除，jobs=%d err=%v", n, err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil || len(failed) != 1 || failed[0].Name != "poison" {
		t.Fatalf("失败归档不符: %v %+v", err, failed)
	}
}

// v1.7.0（ADR-025）：PG Lease Renewal 与旧 token 失效。
func TestPGQueueLeaseRenew(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if err := queue.DispatchDB(ctx, db, &countedJob{Name_: "renew", Counter: new(atomic.Int64)}); err != nil {
		t.Fatal(err)
	}
	b := queue.NewPostgresBackend(db)
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.ClaimToken == "" {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	var future bool
	rows, err := db.Query(ctx, `SELECT lease_until > now() FROM "rise_jobs" WHERE id = $1`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		if err := rows.Scan(&future); err != nil {
			t.Fatal(err)
		}
	}
	rows.Close()
	if !future {
		t.Fatal("续期后 lease_until 应在未来")
	}
	// 再次过期重投，新 Worker 重新认领后旧 token 续期必须 conflict
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 1 {
		t.Fatalf("RequeueExpired=%d,%v", n, err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("Claim#2: %v %+v", err, c2)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token 续期应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, *c2, time.Minute); err != nil {
		t.Fatalf("新 token 续期应成功: %v", err)
	}
	if err := b.CompleteClaimed(ctx, *c2); err != nil {
		t.Fatalf("清理测试任务失败: %v", err)
	}
}

// v1.7.7 P1-09：空队列 Lag 返回 0（不得因 NULL 扫描报错）。
func TestPGQueueLagEmpty(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	lag, err := queue.NewPostgresBackend(db).Lag(context.Background())
	if err != nil {
		t.Fatalf("空队列 Lag 不应报错: %v", err)
	}
	if lag != 0 {
		t.Fatalf("空队列 Lag 应为 0: %v", lag)
	}
}

// v1.7.7 P2-12：失败任务归档保留元数据，RetryFailed 在事务中恢复 max_attempts/priority/trace_id。
func TestPGQueueRetryFailedRestoresMetadata(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	q, err := db.Query(ctx, `INSERT INTO "rise_failed_jobs" (name, payload, error, max_attempts, priority, trace_id)
VALUES ('meta_job', '{"k":1}'::jsonb, 'boom', 7, 4, 'trace-abc') RETURNING id`)
	if err != nil {
		t.Fatal(err)
	}
	if !q.Next() {
		q.Close()
		t.Fatal("插入失败任务未返回 id")
	}
	var fid int64
	if err := q.Scan(&fid); err != nil {
		q.Close()
		t.Fatal(err)
	}
	q.Close()

	backend := queue.NewPostgresBackend(db)
	failed, err := backend.Failed(ctx, 10)
	if err != nil || len(failed) != 1 {
		t.Fatalf("Failed: %v %+v", err, failed)
	}
	f := failed[0]
	if f.MaxAttempts != 7 || f.Priority != 4 || f.TraceID != "trace-abc" {
		t.Fatalf("FailedJob 元数据未读取: %+v", f)
	}
	n, err := backend.RetryFailed(ctx, []string{f.ID})
	if err != nil || n != 1 {
		t.Fatalf("RetryFailed: n=%d err=%v", n, err)
	}
	rows, err := db.Query(ctx, `SELECT max_attempts, priority, trace_id FROM "rise_jobs" WHERE name = 'meta_job'`)
	if err != nil || !rows.Next() {
		t.Fatalf("重投后 rise_jobs 应存在: %v", err)
	}
	var maxAttempts, priority int
	var traceID *string
	if err := rows.Scan(&maxAttempts, &priority, &traceID); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if maxAttempts != 7 || priority != 4 || traceID == nil || *traceID != "trace-abc" {
		t.Fatalf("重投元数据未恢复: max=%d priority=%d trace=%v", maxAttempts, priority, traceID)
	}
	if nFailed, err := db.Table("rise_failed_jobs").Count(ctx); err != nil || nFailed != 0 {
		t.Fatalf("重投后失败表应清空: n=%d err=%v", nFailed, err)
	}
}

type drainMarkerJob struct{}

func (drainMarkerJob) Name() string                 { return "drain_slow" }
func (drainMarkerJob) Handle(context.Context) error { return nil }

type blockingDrainJob struct {
	started chan struct{}
	release chan struct{}
}

func (j *blockingDrainJob) Name() string { return "drain_slow" }
func (j *blockingDrainJob) Handle(ctx context.Context) error {
	close(j.started)
	select {
	case <-j.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// v1.7.11 P1-04：真实 PG 队列停机时在途任务在宽限期内完成并删除任务行，不被立即取消。
func TestPGQueueGracefulDrainCompletesInFlight(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if err := queue.DispatchDB(ctx, db, drainMarkerJob{}); err != nil {
		t.Fatal(err)
	}
	job := &blockingDrainJob{started: make(chan struct{}), release: make(chan struct{})}
	w := queue.NewWorker(queue.NewPostgresBackend(db), queue.HandlerRegistry{
		"drain_slow": func([]byte) (queue.Job, error) { return job, nil },
	}, queue.WithPollInterval(20*time.Millisecond), queue.WithShutdownTimeout(2*time.Second))
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.Run(runCtx) }()
	select {
	case <-job.started:
	case <-time.After(3 * time.Second):
		t.Fatal("任务未开始")
	}
	cancel()
	select {
	case err := <-done:
		t.Fatalf("停机不应在任务完成前返回: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(job.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("drain 完成应正常退出: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("任务完成后 Worker 未退出")
	}
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("在途任务应完成后删除任务行: %d", n)
	}
}

// RG20-042：真实 PG 下停机宽限期满取消在途任务并立即重排（不等待长租约过期）。
type stuckShutdownPayload struct{}

func (stuckShutdownPayload) Name() string                 { return "stuck_shutdown" }
func (stuckShutdownPayload) Handle(context.Context) error { return nil }

type stuckShutdownRunnable struct {
	started  chan struct{}
	canceled chan struct{}
}

func (j *stuckShutdownRunnable) Name() string { return "stuck_shutdown" }
func (j *stuckShutdownRunnable) Handle(ctx context.Context) error {
	close(j.started)
	<-ctx.Done()
	close(j.canceled)
	return ctx.Err()
}

func TestPGQueueShutdownTimeoutRequeuesInFlight(t *testing.T) {
	db := qTestDB(t)
	qReset(t, db)
	ctx := context.Background()
	if err := queue.DispatchDB(ctx, db, stuckShutdownPayload{}); err != nil {
		t.Fatal(err)
	}
	job := &stuckShutdownRunnable{started: make(chan struct{}), canceled: make(chan struct{})}
	w := queue.NewWorker(queue.NewPostgresBackend(db), queue.HandlerRegistry{
		"stuck_shutdown": func([]byte) (queue.Job, error) { return job, nil },
	}, queue.WithPollInterval(20*time.Millisecond), queue.WithLease(time.Minute),
		queue.WithShutdownTimeout(100*time.Millisecond))
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- w.Run(runCtx) }()
	select {
	case <-job.started:
	case <-time.After(3 * time.Second):
		t.Fatal("任务未开始")
	}
	cancel()
	select {
	case <-job.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("停机超时应取消在途任务 ctx")
	}
	select {
	case err := <-done:
		if !errors.Is(err, errs.ErrTimeout) {
			t.Fatalf("停机超时应返回 timeout 错误: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Worker 未退出")
	}
	// 立即重排为 pending：attempts=1、租约与 token 清空（不依赖租约过期）。
	rows, err := db.Query(ctx, `SELECT status, attempts, lease_until IS NULL, claim_token IS NULL
FROM "rise_jobs" WHERE name = 'stuck_shutdown'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("重排后的任务行不存在（应 pending 而非归档）")
	}
	var status string
	var attempts int
	var leaseNull, tokenNull bool
	if err := rows.Scan(&status, &attempts, &leaseNull, &tokenNull); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || attempts != 1 || !leaseNull || !tokenNull {
		t.Fatalf("停机超时任务应立即重排 pending/attempts=1/清空租约与 token: status=%s attempts=%d leaseNull=%v tokenNull=%v",
			status, attempts, leaseNull, tokenNull)
	}
}
