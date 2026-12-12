package queue

import (
	"context"
	"time"
)

// Backend 是队列存储抽象（P4 解耦边界，ADR-008）：
// PostgresBackend（D13 默认）与 RedisBackend（v1.1）均实现。
// 语义约定：至少一次（at-least-once）；Claim 后在租约内未 Complete 的任务
// 由 RequeueExpired 重投；Fail 按 attempts/max_attempts 决定重排或归档。
type Backend interface {
	// Ensure 建表/键（幂等）。
	Ensure(ctx context.Context) error
	// Enqueue 投递任务；UniqueKey 非空时冲突 → DO NOTHING。
	Enqueue(ctx context.Context, spec EnqueueSpec) error
	// Claim 认领一条可执行任务（SKIP LOCKED / 原子弹出）；无任务返回 (nil, nil)。
	Claim(ctx context.Context, lease time.Duration) (*Claimed, error)
	// Complete 标记任务完成（删除队列行）。
	Complete(ctx context.Context, id string) error
	// Fail 处理失败：attempts < max → 重排（runAt）；耗尽 → 归档。
	Fail(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error
	// RequeueExpired 租约过期的 running 任务重投，返回数量。
	RequeueExpired(ctx context.Context) (int64, error)
	// Failed 列出归档的失败任务。
	Failed(ctx context.Context, limit int) ([]FailedJob, error)
	// RetryFailed 重投失败任务。
	RetryFailed(ctx context.Context, ids []string) (int64, error)
	// Lag 积压指标（v1.3.4 契约收口，按驱动语义）：
	//   PostgreSQL = 最早 pending 任务的等待秒数；
	//   Redis = ready 队列条数（驱动能力差异，见 ADR-008——秒数化需
	//   O(n) 扫描，收益不抵复杂度）。消费方按部署驱动解读。
	Lag(ctx context.Context) (float64, error)
}

// EnqueueSpec 投递参数。
type EnqueueSpec struct {
	Name        string
	Payload     []byte
	RunAt       time.Time
	MaxAttempts int
	Priority    int
	UniqueKey   string
	TraceID     string // 可选（WithTraceID）；PG 落 rise_jobs.trace_id，Redis 落 data hash id:trace（v1.4.0 E2）
}

// Claimed 一条被认领的任务。
type Claimed struct {
	ID          string
	Name        string
	Payload     []byte
	Attempts    int
	MaxAttempts int
	TraceID     string // PG/Redis 均回填（v1.4.0 E2）；RetryFailed 重投不保留 trace
}

// FailedJob 归档的失败任务。
// MaxAttempts/Priority 由 Redis 驱动在归档时填充，RetryFailed 用它们还原
// 任务元数据（PG 驱动走 rise_failed_jobs 表列，重投取表默认值）。
type FailedJob struct {
	ID          string
	Name        string
	Payload     []byte
	Error       string
	FailedAt    time.Time
	MaxAttempts int
	Priority    int
}
