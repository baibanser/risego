// Package queue 是任务队列（D13）：Backend 抽象（ADR-008）+ PostgreSQL 驱动（D13 默认）
// 与 Redis 驱动（v1.1）。至少一次语义（at-least-once）；租约超时重投；指数退避重试；
// 延迟/唯一任务/优先级/并发/优雅停机（总纲 §9.2）。
// Job 依赖经构造函数注入到 Job 结构体（D03）。
package queue

import (
	"context"
	"encoding/json"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/metrics"
)

// Job 任务接口：Name 用于 payload 还原与观测；Handle 携带业务逻辑。
type Job interface {
	Name() string
	Handle(ctx context.Context) error
}

// DispatchOption 投递选项。
type DispatchOption func(*dispatchOpts)

type dispatchOpts struct {
	delay      time.Duration
	maxAttempt int
	uniqueKey  string
	priority   int
	traceID    string
	metrics    *metrics.Metrics
}

// Delay 延迟投递。
func Delay(d time.Duration) DispatchOption { return func(o *dispatchOpts) { o.delay = d } }

// MaxAttempts 最大尝试次数（默认 5，总纲 §9.2）。
func MaxAttempts(n int) DispatchOption { return func(o *dispatchOpts) { o.maxAttempt = n } }

// Unique 唯一任务：同 key 的 pending 任务存在时不重复投递。
func Unique(key string) DispatchOption { return func(o *dispatchOpts) { o.uniqueKey = key } }

// WithTraceID 携带 trace id（v1.4.0 E2）：PG 落 rise_jobs.trace_id，
// Redis 落 data hash id:trace（v1.4.1）；worker 认领后经
// queue.TraceIDFrom(ctx) 读取（HTTP→Queue 贯穿终点）。
func WithTraceID(tid string) DispatchOption { return func(o *dispatchOpts) { o.traceID = tid } }

// Priority 优先级（大者先出队）。
func Priority(p int) DispatchOption { return func(o *dispatchOpts) { o.priority = p } }

// WithDispatchMetrics 投递侧指标注入（v1.4.0 D）：DispatchTx 成功/失败分别计入
// risego_queue_jobs_total{result="enqueued"/"enqueue_failed"}。
// metrics 经注入传递（D03；metrics.New 会注册全局 Prometheus collector，
// 不能包级自建第二实例）。
func WithDispatchMetrics(m *metrics.Metrics) DispatchOption {
	return func(o *dispatchOpts) { o.metrics = m }
}

// EnsureTables 建任务表与失败表（幂等；也可经 migrate 管理）。
func EnsureTables(ctx context.Context, db *database.DB) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS "rise_jobs" (
  id BIGSERIAL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  payload JSONB NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'pending',
  priority INTEGER NOT NULL DEFAULT 0,
  run_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  attempts INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 5,
  unique_key VARCHAR(255),
  claimed_at TIMESTAMPTZ,
  lease_until TIMESTAMPTZ,
  last_error TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uidx_rise_jobs_unique_key
  ON "rise_jobs" ("unique_key") WHERE "unique_key" IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_rise_jobs_claim
  ON "rise_jobs" ("status", "run_at", "priority" DESC)`,
		`CREATE TABLE IF NOT EXISTS "rise_failed_jobs" (
  id BIGSERIAL PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  payload JSONB NOT NULL,
  error TEXT NOT NULL,
  failed_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`,
		// v1.4.0 E2：trace 贯穿列（存量表兼容——ADD COLUMN IF NOT EXISTS）
		`ALTER TABLE "rise_jobs" ADD COLUMN IF NOT EXISTS trace_id VARCHAR(64)`,
		// v1.6.1：租约所有权令牌（ADR-024；存量表兼容）
		`ALTER TABLE "rise_jobs" ADD COLUMN IF NOT EXISTS claim_token TEXT`,
		// v1.7.7：失败任务归档元数据（RetryFailed 恢复优先级/最大尝试/trace）
		`ALTER TABLE "rise_failed_jobs" ADD COLUMN IF NOT EXISTS max_attempts INTEGER NOT NULL DEFAULT 5`,
		`ALTER TABLE "rise_failed_jobs" ADD COLUMN IF NOT EXISTS priority INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE "rise_failed_jobs" ADD COLUMN IF NOT EXISTS trace_id VARCHAR(64)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			return errs.Wrap(err, "internal_error", "queue: 建表失败")
		}
	}
	return nil
}

// Dispatch 投递任务（payload JSON + JobName 还原，总纲 §9.2）。
func Dispatch(ctx context.Context, backend Backend, job Job, opts ...DispatchOption) (retErr error) {
	if backend == nil {
		return errs.NewError("invalid_argument", "queue: Dispatch backend 不能为 nil")
	}
	if job == nil {
		return errs.NewError("invalid_argument", "queue: Dispatch job 不能为 nil")
	}
	o := dispatchOpts{maxAttempt: 5}
	for _, f := range opts {
		f(&o)
	}
	if o.maxAttempt <= 0 {
		return errs.NewError("invalid_argument", "queue: MaxAttempts 必须 > 0")
	}
	ctx, span := startQueuePublishSpan(ctx, job.Name())
	defer func() { endQueueSpan(span, retErr) }()
	if o.traceID == "" {
		if sc := span.SpanContext(); sc.IsValid() {
			o.traceID = sc.TraceID().String()
		}
	}
	payload, err := json.Marshal(job)
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "queue: 任务序列化失败")
	}
	runAt := time.Now().UTC()
	if o.delay > 0 {
		runAt = runAt.Add(o.delay)
	}
	return backend.Enqueue(ctx, EnqueueSpec{
		Name:        job.Name(),
		Payload:     payload,
		RunAt:       runAt,
		MaxAttempts: o.maxAttempt,
		Priority:    o.priority,
		UniqueKey:   o.uniqueKey,
		TraceID:     o.traceID,
	})
}

// DispatchDB 兼容 helper：从 *database.DB 构造 PG 后端并投递。
func DispatchDB(ctx context.Context, db *database.DB, job Job, opts ...DispatchOption) error {
	return Dispatch(ctx, NewPostgresBackend(db), job, opts...)
}

// DispatchTx 事务内投递（v1.4.0 D，ADR-018）：Transactional Outbox——
// job 与业务写**同事务原子提交**（rise_jobs 即队列存储，业务回滚则任务
// 回滚，无 relay 进程、无投递丢失窗口）；worker 的 Claim 天然扫描已提交
// 的 pending 行。显式传 tx（docs/04 §7 第 9 条，
// 与 ADR-003 event.DispatchAfterCommit 同风格，不经 ctx 探测）。
// 幂等消费责任边界见 docs/queue-contract.md。
func DispatchTx(ctx context.Context, tx *database.Tx, job Job, opts ...DispatchOption) (retErr error) {
	if tx == nil {
		return errs.NewError("invalid_argument", "queue: DispatchTx tx 不能为 nil")
	}
	if job == nil {
		return errs.NewError("invalid_argument", "queue: DispatchTx job 不能为 nil")
	}
	o := dispatchOpts{maxAttempt: 5}
	for _, f := range opts {
		f(&o)
	}
	if o.maxAttempt <= 0 {
		return errs.NewError("invalid_argument", "queue: MaxAttempts 必须 > 0")
	}
	ctx, span := startQueuePublishSpan(ctx, job.Name())
	defer func() { endQueueSpan(span, retErr) }()
	if o.traceID == "" {
		if sc := span.SpanContext(); sc.IsValid() {
			o.traceID = sc.TraceID().String()
		}
	}
	payload, err := json.Marshal(job)
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "queue: 任务序列化失败")
	}
	runAt := time.Now().UTC()
	if o.delay > 0 {
		runAt = runAt.Add(o.delay)
	}
	spec := EnqueueSpec{
		Name:        job.Name(),
		Payload:     payload,
		RunAt:       runAt,
		MaxAttempts: o.maxAttempt,
		Priority:    o.priority,
		UniqueKey:   o.uniqueKey,
		TraceID:     o.traceID,
	}
	b := &PostgresBackend{}
	err = b.EnqueueTx(ctx, tx, spec)
	if o.metrics != nil {
		result := "enqueued"
		if err != nil {
			result = "enqueue_failed"
		}
		o.metrics.IncQueueJob(spec.Name, result)
	}
	if err != nil {
		return err
	}
	return nil
}

// backoff 指数退避：5s 起步 ×2，封顶 10 分钟。
func backoff(attempt int) time.Duration {
	d := 5 * time.Second
	for i := 1; i < attempt && d < 10*time.Minute; i++ {
		d *= 2
	}
	if d > 10*time.Minute {
		d = 10 * time.Minute
	}
	return d
}
