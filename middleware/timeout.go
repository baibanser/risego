package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/baibanser/risego/v2"
)

// RequestTimeout 单请求超时（总纲 §6.3 三层超时之一）：
// 作用于 handler 的 ctx；超时后 handler 返回 DeadlineExceeded → 504 包络。
func RequestTimeout(d time.Duration) risego.Middleware {
	if d <= 0 {
		panic("middleware: RequestTimeout 时长必须 > 0")
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			ctx, cancel := context.WithTimeout(c.Context, d)
			defer cancel()
			// 同步替换 c.Context 与 Request().Context()，并在 next 返回后恢复，
			// 避免外层中间件/正常完成后的请求看到已取消的临时 context（ADR-102）。
			restore := c.SetContext(ctx)
			defer restore()
			return next(c)
		}
	}
}

// BodyLimit 请求体大小上限（总纲 §6.3）。
// 超限在读 body 时以 *http.MaxBytesError 暴露，Bind/上传统一映射为 413。
func BodyLimit(n int64) risego.Middleware {
	if n <= 0 {
		panic("middleware: BodyLimit 上限必须 > 0")
	}
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			// 统一经 Context.SetBodyLimit：即使表单预解析发生在本中间件之前，
			// 也按最严上限拒绝超限请求（ADR-102）。
			if err := c.SetBodyLimit(n); err != nil {
				return err
			}
			return next(c)
		}
	}
}

// MaxBytesErr 判定 helper：Bind/上传将 *http.MaxBytesError 映射为 413。
func MaxBytesErr(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}
