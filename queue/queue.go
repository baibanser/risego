// Package queue 是任务队列（D13：v1 仅 PostgreSQL 驱动，SKIP LOCKED）：
// 至少一次语义（at-least-once）、租约超时重投、指数退避重试、
// 延迟/唯一任务/优先级/并发/优雅停机（总纲 §9.2）。
// Job 依赖经构造函数注入到 Job 结构体（D03），Handle 签名为
// Handle(ctx) error——偏离总纲的 worker.Deps 形态（依赖显式注入更符合 P3）。
package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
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
}

// Delay 延迟投递。
func Delay(d time.Duration) DispatchOption { return func(o *dispatchOpts) { o.delay = d } }

// MaxAttempts 最大尝试次数（默认 5，总纲 §9.2）。
func MaxAttempts(n int) DispatchOption { return func(o *dispatchOpts) { o.maxAttempt = n } }

// Unique 唯一任务：同 key 的 pending 任务存在时不重复投递。
func Unique(key string) DispatchOption { return func(o *dispatchOpts) { o.uniqueKey = key } }

// Priority 优先级（大者先出队）。
func Priority(p int) DispatchOption { return func(o *dispatchOpts) { o.priority = p } }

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
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			return errs.Wrap(err, "internal_error", "queue: 建表失败")
		}
	}
	return nil
}

// Dispatch 投递任务（payload JSON + JobName 还原，总纲 §9.2）。
func Dispatch(ctx context.Context, db *database.DB, job Job, opts ...DispatchOption) (int64, error) {
	o := dispatchOpts{maxAttempt: 5}
	for _, f := range opts {
		f(&o)
	}
	payload, err := json.Marshal(job)
	if err != nil {
		return 0, errs.Wrap(err, "invalid_argument", "queue: 任务序列化失败")
	}
	runAt := time.Now().UTC()
	if o.delay > 0 {
		runAt = runAt.Add(o.delay)
	}
	insert := map[string]any{
		"name":         job.Name(),
		"payload":      string(payload),
		"run_at":       runAt,
		"max_attempts": o.maxAttempt,
		"priority":     o.priority,
	}
	if o.uniqueKey != "" {
		// 唯一任务：同 unique_key 冲突 → DO NOTHING（显式 key 优于隐式摘要）
		if _, err := db.Table("rise_jobs").Upsert(ctx, insert,
			[]string{"unique_key"}, nil); err != nil {
			return 0, wrapDB(err)
		}
		return 0, nil
	}
	if _, err := db.Table("rise_jobs").Insert(ctx, insert); err != nil {
		return 0, wrapDB(err)
	}
	return 0, nil
}

// claimSQL 认领一条任务：FOR UPDATE SKIP LOCKED（多 worker 安全）。
const claimSQL = `UPDATE "rise_jobs" SET status = 'running', claimed_at = now(),
  lease_until = now() + make_interval(secs => $1)
WHERE id = (
  SELECT id FROM "rise_jobs"
  WHERE status = 'pending' AND run_at <= now()
  ORDER BY "priority" DESC, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING id, name, payload, attempts, max_attempts`

// requeueExpired 将租约过期的 running 任务重投（至少一次语义：
// worker 崩溃/kill -9 后任务必达，文档 05 §2.3）。
func requeueExpired(ctx context.Context, db *database.DB) (int64, error) {
	n, err := db.Raw(ctx, `UPDATE "rise_jobs" SET status = 'pending', lease_until = NULL
WHERE status = 'running' AND lease_until IS NOT NULL AND lease_until < now()`)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// backoff 指数退避：base * 2^(attempts-1)，封顶 10 分钟。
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

// claimed 一条被认领的任务。
type claimed struct {
	ID          int64
	Name        string
	Payload     []byte
	Attempts    int
	MaxAttempts int
}

func wrapDB(err error) error {
	if err == nil {
		return nil
	}
	return errs.Wrap(err, "internal_error", "queue: 数据库操作失败")
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
