package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/queue"
)

func openQueueTestDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := queue.EnsureTables(ctx, db); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return ctx, db
}

type testJob struct{ name string }

func (j *testJob) Name() string                     { return j.name }
func (j *testJob) Handle(ctx context.Context) error { return nil }

type noopJob struct{}

func (noopJob) Name() string                     { return "noop" }
func (noopJob) Handle(ctx context.Context) error { return nil }

func countJobs(t *testing.T, ctx context.Context, db *database.DB) int64 {
	t.Helper()
	n, err := db.Table("rise_jobs").Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPostgresBackendLifecycle(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)
	if err := b.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	// Enqueue：unique + trace；重复 unique 静默忽略
	spec := queue.EnqueueSpec{Name: "mail", Payload: []byte(`{}`), RunAt: time.Now().UTC(), MaxAttempts: 3, Priority: 2, UniqueKey: "u1", TraceID: "t1"}
	if err := b.Enqueue(ctx, spec); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := b.Enqueue(ctx, spec); err != nil {
		t.Fatalf("Enqueue 重复 unique: %v", err)
	}
	if n := countJobs(t, ctx, db); n != 1 {
		t.Fatalf("unique 去重后应 1 行: %d", n)
	}

	// Claim
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.ID == "" || c.Name != "mail" || c.TraceID != "t1" || c.ClaimToken == "" {
		t.Fatalf("Claim 不符: %v %+v", err, c)
	}
	// RenewLease；错误 token → conflict
	if err := b.RenewLease(ctx, *c, time.Minute); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	bad := *c
	bad.ClaimToken = "wrong-token"
	if err := b.RenewLease(ctx, bad, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误 token 续期应 conflict: %v", err)
	}
	if err := b.CompleteClaimed(ctx, bad); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("错误 token 完成应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, queue.Claimed{ID: c.ID}, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("空 token 续期应 conflict: %v", err)
	}

	// FailClaimed 重排（attempts=1 < 3）→ 重新 Claim → 达到上限归档
	if err := b.FailClaimed(ctx, *c, 1, time.Now().UTC().Add(-time.Second), "boom"); err != nil {
		t.Fatalf("FailClaimed 重排: %v", err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil || c2.Attempts != 1 || c2.TraceID != "t1" {
		t.Fatalf("重排后 Claim 不符: %v %+v", err, c2)
	}
	if err := b.FailClaimed(ctx, *c2, 3, time.Now().UTC(), "boom-final"); err != nil {
		t.Fatalf("FailClaimed 归档: %v", err)
	}
	if n := countJobs(t, ctx, db); n != 0 {
		t.Fatalf("归档后任务行应删除: %d", n)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil || len(failed) != 1 {
		t.Fatalf("Failed: %v %+v", err, failed)
	}
	f := failed[0]
	if f.Name != "mail" || f.TraceID != "t1" || f.MaxAttempts != 3 || f.Priority != 2 {
		t.Fatalf("归档元数据不符: %+v", f)
	}

	// RetryFailed 恢复元数据并在单事务内重投
	moved, err := b.RetryFailed(ctx, []string{f.ID})
	if err != nil || moved != 1 {
		t.Fatalf("RetryFailed: %d %v", moved, err)
	}
	if moved0, err := b.RetryFailed(ctx, nil); err != nil || moved0 != 0 {
		t.Fatalf("空 RetryFailed: %d %v", moved0, err)
	}
	c3, err := b.Claim(ctx, time.Minute)
	if err != nil || c3 == nil || c3.TraceID != "t1" || c3.MaxAttempts != 3 {
		t.Fatalf("重投后 Claim 不符: %v %+v", err, c3)
	}
	if rows, err := db.QueryRaw(ctx, `SELECT priority FROM "rise_jobs" WHERE id = $1`, c3.ID); err != nil || len(rows) != 1 {
		t.Fatalf("重投后查询优先级失败: %v %v", err, rows)
	} else if p, ok := rows[0]["priority"].(int32); !ok || p != 2 {
		t.Fatalf("重投后优先级应恢复 2: %#v", rows[0]["priority"])
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 0 {
		t.Fatalf("无过期租约 RequeueExpired: %d %v", n, err)
	}
	if err := b.CompleteClaimed(ctx, *c3); err != nil {
		t.Fatalf("CompleteClaimed: %v", err)
	}
	if lag, err := b.Lag(ctx); err != nil || lag != 0 {
		t.Fatalf("空队列 Lag: %v %v", lag, err)
	}
}

// 旧接口 Complete / Fail（无 token 路径）与任务归档重排。
func TestPostgresBackendLegacyPaths(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "legacy", Payload: []byte(`{}`), RunAt: time.Now().UTC(), MaxAttempts: 2}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	// Fail 带 token 转发 FailClaimed；重排后可再领取
	if err := b.Fail(ctx, *c, 1, time.Now().UTC().Add(-time.Second), "retry"); err != nil {
		t.Fatalf("Fail 重排: %v", err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("重排后 Claim: %v %+v", err, c2)
	}
	// 无 token Fail 重排路径（failUnfenced）
	if err := b.Fail(ctx, queue.Claimed{ID: c2.ID, MaxAttempts: 3}, 1, time.Now().UTC().Add(-time.Second), "unfenced retry"); err != nil {
		t.Fatalf("Fail 无 token 重排: %v", err)
	}
	c2b, err := b.Claim(ctx, time.Minute)
	if err != nil || c2b == nil {
		t.Fatalf("无 token 重排后 Claim: %v %+v", err, c2b)
	}
	// 无 token 路径直接归档
	if err := b.Fail(ctx, queue.Claimed{ID: c2b.ID, MaxAttempts: 3}, 3, time.Now().UTC(), "done"); err != nil {
		t.Fatalf("Fail 归档: %v", err)
	}
	if failed, err := b.Failed(ctx, 0); err != nil || len(failed) != 1 {
		t.Fatalf("Failed(0) 默认 limit: %v %+v", err, failed)
	}
	// 大 limit 截断 + 缺失 ID 重投
	if failed, err := b.Failed(ctx, 600); err != nil || len(failed) != 1 {
		t.Fatalf("Failed(600): %v %+v", err, failed)
	}
	if moved, err := b.RetryFailed(ctx, []string{"999999"}); err != nil || moved != 0 {
		t.Fatalf("缺失 ID RetryFailed: %d %v", moved, err)
	}

	// Complete 直接删除（先重投并完成刚归档的无 trace 任务）
	failed, _ := b.Failed(ctx, 0)
	if moved, err := b.RetryFailed(ctx, []string{failed[0].ID}); err != nil || moved != 1 {
		t.Fatalf("无 trace RetryFailed: %d %v", moved, err)
	}
	rc, err := b.Claim(ctx, time.Minute)
	if err != nil || rc == nil {
		t.Fatalf("重投后 Claim: %v %+v", err, rc)
	}
	if err := b.CompleteClaimed(ctx, *rc); err != nil {
		t.Fatalf("CompleteClaimed 重投任务: %v", err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "direct", Payload: []byte(`{}`), RunAt: time.Now().UTC(), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	c3, err := b.Claim(ctx, time.Minute)
	if err != nil || c3 == nil {
		t.Fatalf("Claim direct: %v %+v", err, c3)
	}
	if err := b.Complete(ctx, c3.ID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if n := countJobs(t, ctx, db); n != 0 {
		t.Fatalf("Complete 后应 0 行: %d", n)
	}
}

// RequeueExpired：租约过期的 running 任务回到 pending。
func TestPostgresBackendRequeueExpired(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "expired", Payload: []byte(`{}`), RunAt: time.Now().UTC(), MaxAttempts: 5}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET lease_until = now() - interval '1 minute' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	n, err := b.RequeueExpired(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RequeueExpired: %d %v", n, err)
	}
	// 过期且 attempts+1 >= max_attempts → 归档
	if _, err := db.Raw(ctx, `UPDATE "rise_jobs" SET status = 'running', attempts = max_attempts - 1, lease_until = now() - interval '1 minute', claim_token = 'tok' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := b.RequeueExpired(ctx); err != nil || n != 0 {
		t.Fatalf("毒任务 RequeueExpired 计数: %d %v", n, err)
	}
	if failed, err := b.Failed(ctx, 5); err != nil || len(failed) != 1 {
		t.Fatalf("毒任务应归档: %v %+v", err, failed)
	}
}

func TestPostgresBackendDispatchAndMetrics(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	b := queue.NewPostgresBackend(db)

	if err := queue.DispatchDB(ctx, db, &testJob{name: "x"}, queue.Delay(time.Hour), queue.Priority(3), queue.WithTraceID("tr")); err != nil {
		t.Fatalf("DispatchDB: %v", err)
	}
	m := metrics.New()
	if err := queue.Dispatch(ctx, b, &testJob{name: "y"}, queue.MaxAttempts(2), queue.Unique("uk"), queue.Priority(1), queue.WithDispatchMetrics(m)); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if n := countJobs(t, ctx, db); n != 2 {
		t.Fatalf("应投递 2 个任务: %d", n)
	}
	// Lag 非空队列可计算
	if lag, err := b.Lag(ctx); err != nil || lag < 0 {
		t.Fatalf("Lag: %v %v", lag, err)
	}
}

// DispatchTx 参数守卫与事务内投递/回滚语义。
func TestDispatchTxGuardsAndErrors(t *testing.T) {
	ctx, db := openQueueTestDB(t)
	if err := queue.DispatchTx(ctx, nil, &testJob{name: "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil tx 应 invalid: %v", err)
	}
	if err := queue.DispatchTx(ctx, nil, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil tx/job 应 invalid: %v", err)
	}
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return queue.DispatchTx(ctx, tx, nil)
	}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil job 应 invalid: %v", err)
	}

	// 提交：任务与事务一起落库
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return queue.DispatchTx(ctx, tx, &testJob{name: "tx-ok"}, queue.WithTraceID("t-tx"))
	}); err != nil {
		t.Fatalf("DispatchTx 提交: %v", err)
	}
	if n := countJobs(t, ctx, db); n != 1 {
		t.Fatalf("提交后应 1 行: %d", n)
	}
	// 回滚：任务不落库
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if err := queue.DispatchTx(ctx, tx, &testJob{name: "tx-rb"}); err != nil {
			return err
		}
		return errors.New("rollback")
	}); err == nil {
		t.Fatal("应回滚")
	}
	if n := countJobs(t, ctx, db); n != 1 {
		t.Fatalf("回滚后不应新增任务: %d", n)
	}
}
