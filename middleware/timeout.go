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
			c.Context = ctx // Context 内嵌字段可直接替换（文档 03 §4.1）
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
			c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, n)
			return next(c)
		}
	}
}

// MaxBytesErr 判定 helper：Bind/上传将 *http.MaxBytesError 映射为 413。
func MaxBytesErr(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}
