// 队列错误包装（与 database.wrapDB 同语义：唯一冲突/序列化冲突专用码，
// 其余统一 internal_error 且原文仅日志可见，S17）。
package queue

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

func wrapDB(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errs.ErrTimeout.WithCause(err)
	}
	if errors.Is(err, context.Canceled) {
		return errs.NewError("client_closed", "请求已取消", errs.WithStatus(499), errs.WithCause(err))
	}
	var ee *errs.Error
	if errors.As(err, &ee) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return errs.Wrap(err, "db.unique_violation", "唯一约束冲突")
		case "40001", "40P01":
			return errs.Wrap(err, "db.deadlock", "数据库冲突，请重试")
		}
	}
	return errs.Wrap(err, "internal_error", "队列数据操作失败")
}

var _ = errs.ErrNotFound

// errLeaseLost 租约所有权校验失败（旧 Worker / 已过期租约）；业务码 conflict。
func errLeaseLost() error {
	return errs.NewError("conflict", "queue: 租约已失效（任务已被重新认领、完成或归档）")
}
