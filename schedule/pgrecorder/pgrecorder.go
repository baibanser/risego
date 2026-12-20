// Package pgrecorder 是 schedule.Recorder 的 PostgreSQL 实现（rise_schedule_runs）。
// 与 schedule 包解耦，由应用显式构造并注入 Runner.WithRecorder。
package pgrecorder

import (
	"context"
	"log/slog"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schedule"
)

// Execer 最小执行能力（*database.DB 与 *database.Tx 均满足）。
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (database.Result, error)
}

// Recorder 将调度执行记录写入 rise_schedule_runs。
type Recorder struct {
	exec Execer
}

// New 构造 Recorder；exec 为 nil 时 Record 记录错误日志且不写入。
func New(exec Execer) *Recorder { return &Recorder{exec: exec} }

// EnsureTable 幂等创建 rise_schedule_runs 表。
func EnsureTable(ctx context.Context, exec Execer) error {
	if exec == nil {
		return errs.NewError("invalid_argument", "schedule/pgrecorder: exec 不能为 nil")
	}
	_, err := exec.Exec(ctx, `CREATE TABLE IF NOT EXISTS "rise_schedule_runs" (
  id BIGSERIAL PRIMARY KEY,
  task TEXT NOT NULL,
  started_at TIMESTAMPTZ NOT NULL,
  duration_ms BIGINT NOT NULL DEFAULT 0,
  error TEXT,
  skipped BOOLEAN NOT NULL DEFAULT FALSE)`)
	if err != nil {
		return errs.Wrap(err, "internal_error", "schedule/pgrecorder: 建表失败")
	}
	_, err = exec.Exec(ctx, `CREATE INDEX IF NOT EXISTS "rise_schedule_runs_task_started_idx"
ON "rise_schedule_runs" (task, started_at DESC)`)
	if err != nil {
		return errs.Wrap(err, "internal_error", "schedule/pgrecorder: 建索引失败")
	}
	return nil
}

// PruneBefore 删除 started_at 早于 before 的记录（按保留期清理，返回删除行数）。
func PruneBefore(ctx context.Context, exec Execer, before time.Time) (int64, error) {
	if exec == nil {
		return 0, errs.NewError("invalid_argument", "schedule/pgrecorder: exec 不能为 nil")
	}
	tag, err := exec.Exec(ctx, `DELETE FROM "rise_schedule_runs" WHERE started_at < $1`, before)
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "schedule/pgrecorder: 清理记录失败")
	}
	return tag.RowsAffected(), nil
}

// Record 实现 schedule.Recorder（尽力写入；写入失败仅记录错误日志，不影响调度主流程）。
func (r *Recorder) Record(ctx context.Context, rec schedule.RunRecord) {
	if r == nil || r.exec == nil {
		slog.Default().Error("schedule/pgrecorder: exec 未初始化")
		return
	}
	var errText any
	if rec.Err != nil {
		errText = rec.Err.Error()
	}
	// 停机时 ctx 可能已取消：使用 WithoutCancel + 短超时确保执行记录尽量落库。
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := r.exec.Exec(wctx,
		`INSERT INTO "rise_schedule_runs" (task, started_at, duration_ms, error, skipped)
VALUES ($1, $2, $3, $4, $5)`,
		rec.Task, rec.StartedAt, rec.Duration.Milliseconds(), errText, rec.Skipped,
	); err != nil {
		slog.Default().Error("schedule/pgrecorder: 写入执行记录失败", "task", rec.Task, "error", err)
	}
}
