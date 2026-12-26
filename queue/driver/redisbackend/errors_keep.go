package redisbackend

import (
	"context"
	"errors"

	"github.com/baibanser/risego/v2/errs"
)

// wrapKeep 为组件补充上下文的同时保留已标准化 *errs.Error 的 Code/Status，
// 并把 context 取消/超时映射为统一错误码（ADR-100）。
func wrapKeep(err error, message string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errs.ErrTimeout.WithCause(err)
	}
	if errors.Is(err, context.Canceled) {
		return errs.NewError("client_closed", "请求已取消", errs.WithCause(err))
	}
	var ee *errs.Error
	if errors.As(err, &ee) {
		return err
	}
	return errs.Wrap(err, "internal_error", message)
}
