// PostgresBackend 实现 Backend（D13 默认驱动）。
// PG 特有能力：FOR UPDATE SKIP LOCKED、事务化 claim、advisory 不可用（无）。
package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// PostgresBackend PostgreSQL 队列驱动（D13 默认）。
type PostgresBackend struct {
	db *database.DB
}

// NewPostgresBackend 构造 PG 驱动。
func NewPostgresBackend(db *database.DB) *PostgresBackend {
	return &PostgresBackend{db: db}
}

func (b *PostgresBackend) Ensure(ctx context.Context) error {
	return EnsureTables(ctx, b.db)
}

func (b *PostgresBackend) Enqueue(ctx context.Context, spec EnqueueSpec) error {
	insert := map[string]any{
		"name":         spec.Name,
		"payload":      string(spec.Payload),
		"run_at":       spec.RunAt,
		"max_attempts": spec.MaxAttempts,
		"priority":     spec.Priority,
	}
	if spec.UniqueKey != "" {
		insert["unique_key"] = spec.UniqueKey
		// 唯一任务：partial unique index（WHERE unique_key IS NOT NULL）要求
		// conflict target 带同款谓词（修复：QueryBuilder.Upsert 无谓词导致 PG 报错）
		_, err := b.db.Raw(ctx, `INSERT INTO "rise_jobs"
  (name, payload, run_at, max_attempts, priority, unique_key, trace_id)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''))
ON CONFLICT (unique_key) WHERE unique_key IS NOT NULL DO NOTHING`,
			spec.Name, string(spec.Payload), spec.RunAt, spec.MaxAttempts, spec.Priority, spec.UniqueKey, spec.TraceID)
		if err != nil {
			return wrapDB(err)
		}
		return nil
	}
	if spec.TraceID != "" {
		insert["trace_id"] = spec.TraceID
	}
	if _, err := b.db.Table("rise_jobs").Insert(ctx, insert); err != nil {
		return wrapDB(err)
	}
	return nil
}

// EnqueueTx 事务内投递（v1.4.0 D，ADR-018）：INSERT 在给定事务内执行，
// 与业务写同事务原子提交。仅接受 PG 事务（DispatchTx 守卫；本方法为
// 后端级公开形态，常规路径用 DispatchTx）。SQL 与 Enqueue 一致：
// unique_key 为 NULL 时 partial unique 谓词不命中（不冲突）；
// 非 NULL 冲突 → ON CONFLICT DO NOTHING（与 Enqueue 静默语义一致）。
func (b *PostgresBackend) EnqueueTx(ctx context.Context, tx *database.Tx, spec EnqueueSpec) error {
	if tx.Dialect() != database.DialectPostgres {
		return errs.NewError("invalid_argument",
			"queue: EnqueueTx 仅支持 PostgreSQL 事务（ADR-018）")
	}
	var uniqueKey any
	if spec.UniqueKey != "" {
		uniqueKey = spec.UniqueKey
	}
	_, err := tx.Raw(ctx, `INSERT INTO "rise_jobs"
  (name, payload, run_at, max_attempts, priority, unique_key, trace_id)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''))
ON CONFLICT (unique_key) WHERE unique_key IS NOT NULL DO NOTHING`,
		spec.Name, string(spec.Payload), spec.RunAt, spec.MaxAttempts, spec.Priority, uniqueKey, spec.TraceID)
	if err != nil {
		return wrapDB(err)
	}
	return nil
}

// claimSQL 认领一条任务：FOR UPDATE SKIP LOCKED（多 worker 安全）；
// v1.4.0 E2：RETURNING 增补 trace_id（贯穿通道，见 docs/queue-contract.md）；
// v1.6.1（ADR-024）：生成本次认领的 claim_token 并回填。
const claimSQL = `UPDATE "rise_jobs" SET status = 'running', claimed_at = now(),
  lease_until = now() + make_interval(secs => $1),
  claim_token = gen_random_uuid()::text
WHERE id = (
  SELECT id FROM "rise_jobs"
  WHERE status = 'pending' AND run_at <= now()
  ORDER BY "priority" DESC, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING id, name, payload, attempts, max_attempts, trace_id, claim_token`

func (b *PostgresBackend) Claim(ctx context.Context, lease time.Duration) (*Claimed, error) {
	rows, err := b.db.Query(ctx, claimSQL, lease.Seconds())
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return nil, wrapDB(rows.Err())
		}
		return nil, nil
	}
	var c Claimed
	var id int64
	var payload string
	var traceID, claimToken *string // NULL → 空串（旧行/未带 trace 的任务）
	if err := rows.Scan(&id, &c.Name, &payload, &c.Attempts, &c.MaxAttempts, &traceID, &claimToken); err != nil {
		return nil, wrapDB(err)
	}
	c.ID = fmt.Sprint(id)
	c.Payload = []byte(payload)
	if traceID != nil {
		c.TraceID = *traceID
	}
	if claimToken != nil {
		c.ClaimToken = *claimToken
	}
	return &c, nil
}

func (b *PostgresBackend) Complete(ctx context.Context, id string) error {
	_, err := b.db.Raw(ctx, `DELETE FROM "rise_jobs" WHERE id = $1`, id)
	return wrapDB(err)
}

// CompleteClaimed 带租约所有权校验的完成（ADR-024）。
func (b *PostgresBackend) CompleteClaimed(ctx context.Context, c Claimed) error {
	n, err := b.db.Raw(ctx,
		`DELETE FROM "rise_jobs" WHERE id = $1 AND claim_token = $2 AND status = 'running'`,
		c.ID, c.ClaimToken)
	if err != nil {
		return wrapDB(err)
	}
	if n == 0 {
		return errLeaseLost()
	}
	return nil
}

// RenewLease 续期当前租约（v1.7.0，ADR-025）：仅当 token 仍匹配时延长 lease_until。
func (b *PostgresBackend) RenewLease(ctx context.Context, c Claimed, lease time.Duration) error {
	if c.ClaimToken == "" {
		return errLeaseLost()
	}
	n, err := b.db.Raw(ctx, `UPDATE "rise_jobs"
SET lease_until = now() + make_interval(secs => $3)
WHERE id = $1 AND claim_token = $2 AND status = 'running'`,
		c.ID, c.ClaimToken, lease.Seconds())
	if err != nil {
		return wrapDB(err)
	}
	if n == 0 {
		return errLeaseLost()
	}
	return nil
}

func (b *PostgresBackend) Fail(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	// 带 token 的 Claimed 走所有权校验；零 token 保留旧调用方兼容语义。
	if c.ClaimToken != "" {
		return b.FailClaimed(ctx, c, nextAttempt, runAt, lastErr)
	}
	return b.failUnfenced(ctx, c, nextAttempt, runAt, lastErr)
}

// FailClaimed 带租约所有权校验的失败重排/归档（ADR-024）。
func (b *PostgresBackend) FailClaimed(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if nextAttempt >= c.MaxAttempts {
		// 单条 CTE：仅当 token/status 匹配时删除并归档，原子且防旧 Worker 归档新租约任务。
		n, err := b.db.Raw(ctx, `WITH del AS (
  DELETE FROM "rise_jobs"
  WHERE id = $1 AND claim_token = $2 AND status = 'running'
  RETURNING name, payload, max_attempts, priority, trace_id
)
INSERT INTO "rise_failed_jobs" (name, payload, error, max_attempts, priority, trace_id)
SELECT name, payload, $3, max_attempts, priority, trace_id FROM del`, c.ID, c.ClaimToken, lastErr)
		if err != nil {
			return wrapDB(err)
		}
		if n == 0 {
			return errLeaseLost()
		}
		return nil
	}
	n, err := b.db.Raw(ctx, `UPDATE "rise_jobs" SET status = 'pending', attempts = $2,
run_at = $3, last_error = $4, lease_until = NULL, claim_token = NULL
WHERE id = $1 AND claim_token = $5 AND status = 'running'`,
		c.ID, nextAttempt, runAt, lastErr, c.ClaimToken)
	if err != nil {
		return wrapDB(err)
	}
	if n == 0 {
		return errLeaseLost()
	}
	return nil
}

func (b *PostgresBackend) failUnfenced(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if nextAttempt >= c.MaxAttempts {
		// 超过最大次数 → rise_failed_jobs（总纲 §9.2）
		if _, err := b.db.Raw(ctx, `INSERT INTO "rise_failed_jobs" (name, payload, error, max_attempts, priority, trace_id)
SELECT name, payload, $2, max_attempts, priority, trace_id FROM "rise_jobs" WHERE id = $1`, c.ID, lastErr); err != nil {
			return wrapDB(err)
		}
		_, err := b.db.Raw(ctx, `DELETE FROM "rise_jobs" WHERE id = $1`, c.ID)
		return wrapDB(err)
	}
	_, err := b.db.Raw(ctx, `UPDATE "rise_jobs" SET status = 'pending', attempts = $2,
run_at = $3, last_error = $4 WHERE id = $1`, c.ID, nextAttempt, runAt, lastErr)
	return wrapDB(err)
}

// RequeueExpired 租约过期的 running 任务重投（v1.6.1，ADR-024）：
// 租约过期视为一次尝试：attempts+1，达到 max_attempts 的毒任务移入失败归档；
// 其余置回 pending 并清空 lease/claim_token。返回实际重投数量。
// v1.7.4 P-06：合并为单条数据修改 CTE 语句（单往返、原子，无空转多语句事务）。
func (b *PostgresBackend) RequeueExpired(ctx context.Context) (int64, error) {
	n, err := b.db.Raw(ctx, `WITH expired AS (
  SELECT id, attempts, max_attempts
  FROM "rise_jobs"
  WHERE status = 'running' AND lease_until IS NOT NULL AND lease_until < now()
),
archived AS (
  INSERT INTO "rise_failed_jobs" (name, payload, error, max_attempts, priority, trace_id)
  SELECT j.name, j.payload, $1, j.max_attempts, j.priority, j.trace_id
  FROM "rise_jobs" j
  JOIN expired e ON e.id = j.id
  WHERE e.attempts + 1 >= e.max_attempts
),
deleted AS (
  DELETE FROM "rise_jobs" j
  USING expired e
  WHERE j.id = e.id AND e.attempts + 1 >= e.max_attempts
)
UPDATE "rise_jobs" j
SET status = 'pending', attempts = j.attempts + 1, lease_until = NULL, claim_token = NULL
FROM expired e
WHERE j.id = e.id AND e.attempts + 1 < e.max_attempts`, "租约过期且达到最大尝试次数")
	if err != nil {
		return 0, wrapDB(err)
	}
	return n, nil
}

func (b *PostgresBackend) Failed(ctx context.Context, limit int) ([]FailedJob, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := b.db.Query(ctx,
		`SELECT id, name, payload::text AS payload, error, failed_at, max_attempts, priority, trace_id FROM "rise_failed_jobs" ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	cols := rows.Columns()
	out := make([]FailedJob, 0, limit)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, wrapDB(err)
		}
		var fj FailedJob
		for i, col := range cols {
			switch col {
			case "id":
				if v, ok := vals[i].(int64); ok {
					fj.ID = fmt.Sprint(v)
				}
			case "name":
				fj.Name, _ = vals[i].(string)
			case "payload":
				fj.Payload = []byte(toString(vals[i]))
			case "error":
				fj.Error, _ = vals[i].(string)
			case "failed_at":
				if t, ok := vals[i].(time.Time); ok {
					fj.FailedAt = t
				}
			case "max_attempts":
				switch n := vals[i].(type) {
				case int32:
					fj.MaxAttempts = int(n)
				case int64:
					fj.MaxAttempts = int(n)
				}
			case "priority":
				switch n := vals[i].(type) {
				case int32:
					fj.Priority = int(n)
				case int64:
					fj.Priority = int(n)
				}
			case "trace_id":
				if s, ok := vals[i].(string); ok {
					fj.TraceID = s
				}
			}
		}
		out = append(out, fj)
	}
	return out, rows.Err()
}

func (b *PostgresBackend) RetryFailed(ctx context.Context, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int64
	// P2-12：重投在单事务内完成（SELECT 元数据 → INSERT rise_jobs → DELETE
	// rise_failed_jobs），进程崩溃不会出现重复或丢失，并恢复 max_attempts/
	// priority/trace_id（v1.7.7）。
	err := b.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		n = 0
		for _, id := range ids {
			rows, err := tx.Query(ctx, `SELECT name, payload::text, max_attempts, priority, trace_id FROM "rise_failed_jobs" WHERE id = $1`, id)
			if err != nil {
				return wrapDB(err)
			}
			if !rows.Next() {
				rows.Close()
				continue
			}
			var name, payload string
			var maxAttempts, priority int
			var traceID *string
			if err := rows.Scan(&name, &payload, &maxAttempts, &priority, &traceID); err != nil {
				rows.Close()
				return wrapDB(err)
			}
			rows.Close()
			var tid any
			if traceID != nil {
				tid = *traceID
			}
			if _, err := tx.Raw(ctx, `INSERT INTO "rise_jobs"
  (name, payload, max_attempts, priority, trace_id)
VALUES ($1, $2, $3, $4, $5)`, name, payload, maxAttempts, priority, tid); err != nil {
				return wrapDB(err)
			}
			if _, err := tx.Raw(ctx, `DELETE FROM "rise_failed_jobs" WHERE id = $1`, id); err != nil {
				return wrapDB(err)
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (b *PostgresBackend) Lag(ctx context.Context) (float64, error) {
	// v1.7.7 P1-09：空队列时 MIN(created_at) 为 NULL，COALESCE 避免把 NULL
	// 扫描到 float64 报错（空闲队列应返回 0）。
	rows, err := b.db.Query(ctx, `SELECT COALESCE(EXTRACT(EPOCH FROM now() - MIN(created_at)), 0)
FROM "rise_jobs" WHERE status = 'pending'`)
	if err != nil {
		return 0, wrapDB(err)
	}
	defer rows.Close()
	if rows.Next() {
		var lag float64
		if err := rows.Scan(&lag); err != nil {
			return 0, wrapDB(err)
		}
		return lag, nil
	}
	return 0, rows.Err()
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return fmt.Sprint(v)
	}
}
