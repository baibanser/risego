// Package pgrecorder 是 schedule.Recorder 的 PostgreSQL 实现（rise_schedule_runs）。
// 与 schedule 包解耦，由应用显式构造并注入 Runner.WithRecorder。
package pgrecorder

import (
	"context"
	"log/slog"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/schedule"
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
	return nil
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
	if _, err := r.exec.Exec(ctx,
		`INSERT INTO "rise_schedule_runs" (task, started_at, duration_ms, error, skipped)
VALUES ($1, $2, $3, $4, $5)`,
		rec.Task, rec.StartedAt, rec.Duration.Milliseconds(), errText, rec.Skipped,
	); err != nil {
		slog.Default().Error("schedule/pgrecorder: 写入执行记录失败", "task", rec.Task, "error", err)
	}
}
