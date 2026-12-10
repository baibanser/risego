package database_test

import (
	"context"

	"github.com/baibanser/risego/errs"
)

// nilContext 返回可用于 panic 用例的 ctx（执行发生在 panic 前，安全）。
func nilContext() context.Context { return context.Background() }

// recoverAsErr 把 panic 值转 error 供测试断言。
func recoverAsErr(v any) error {
	if v == nil {
		return nil
	}
	if e, ok := v.(error); ok {
		return e
	}
	return errs.NewError("internal_error", "panic")
}
