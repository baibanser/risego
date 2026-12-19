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
	// Deprecated: 仅按 id 删除、不校验租约所有权，保留用于旧自定义 Backend 兼容，
	// 计划在 v2.0 移除；内置驱动请使用 FencedBackend.CompleteClaimed（ADR-024/025）。
	Complete(ctx context.Context, id string) error
	// Fail 处理失败：attempts < max → 重排（runAt）；耗尽 → 归档。
	// Deprecated: 对带 ClaimToken 的 Claimed 会校验所有权，但新代码应使用
	// FencedBackend.FailClaimed；旧签名计划在 v2.0 移除（ADR-024/025）。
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

// FencedBackend 可选租约所有权能力（v1.6.1，ADR-024）：
// 内置 Postgres/Redis 驱动实现；Worker 检测到后使用带 ClaimToken 的
// Complete/Fail，防止租约过期的旧 Worker 操作已被新 Worker 认领的任务。
// 保留为可选接口以维持 Backend 公开签名兼容。
type FencedBackend interface {
	// CompleteClaimed 仅当 c.ClaimToken 仍匹配当前租约时完成任务。
	CompleteClaimed(ctx context.Context, c Claimed) error
	// FailClaimed 仅当 c.ClaimToken 仍匹配当前租约时重排或归档任务。
	FailClaimed(ctx context.Context, c Claimed, nextAttempt int, runAt time.Time, lastErr string) error
}

// RenewingBackend 可选租约续期能力（v1.7.0，ADR-025）：Worker 默认对实现该
// 接口且带 ClaimToken 的内置后端按 lease/3 周期续期；续期失败（conflict）时
// 取消 Handler ctx。租约已失效返回业务码 conflict。
type RenewingBackend interface {
	RenewLease(ctx context.Context, c Claimed, lease time.Duration) error
}

// BatchClaimer 可选批量认领能力（P-10 增量接口）：一次往返认领最多 limit 条可执行任务。
// 内置 Postgres/Redis 驱动实现；未实现该接口的后端继续由 Worker 逐条 Claim（兼容旧自定义后端）。
type BatchClaimer interface {
	ClaimBatch(ctx context.Context, lease time.Duration, limit int) ([]Claimed, error)
}

// Claimed 一条被认领的任务。
type Claimed struct {
	ID          string
	Name        string
	Payload     []byte
	ClaimToken  string // 每次认领生成的租约所有权令牌（v1.6.1，ADR-024）
	Attempts    int
	MaxAttempts int
	TraceID     string // PG/Redis 均回填（v1.4.0 E2）；v1.7.9 起失败归档与 RetryFailed 重投保留该字段（历史数据为空串）
}

// FailedJob 归档的失败任务。
// MaxAttempts/Priority/TraceID 由驱动在归档时填充，RetryFailed 用它们还原
// 任务元数据（PG 驱动走 rise_failed_jobs 表列；v1.7.7 起保留元数据）。
type FailedJob struct {
	ID          string
	Name        string
	Payload     []byte
	Error       string
	FailedAt    time.Time
	MaxAttempts int
	Priority    int
	TraceID     string
}
