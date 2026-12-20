// Package middleware 提供内置中间件（文档 03 §10.5）。
// 依赖方向：middleware → 根包 risego（允许：中间件需要 Handler/Context 类型）。
package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/errs"
)

// Recover 恢复 handler 链上的 panic，转 500 包络（S17：堆栈仅进日志）。
// 写出 500 后仍将错误返回给调用链，供 AccessLog/Metrics/Trace 记录 error_code 与 span 错误。
func Recover() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) (retErr error) {
			defer func() {
				if r := recover(); r != nil {
					// 标准库特殊哨兵：重新 panic 交由 net/http 中止连接。
					if r == http.ErrAbortHandler {
						panic(r)
					}
					buf := make([]byte, 64<<10)
					n := runtime.Stack(buf, false)
					c.Logger().Error("panic recovered", "panic", r, "stack", string(buf[:n]))
					var e *errs.Error
					if ee, ok := r.(*errs.Error); ok {
						e = ee
					} else {
						e = errs.ErrInternal
					}
					if c.Response().Committed() {
						retErr = e
						return // 流式已 commit：不再写缓冲错误（文档 03 §5.3）
					}
					c.Response().Abandon()
					writeMapped(c, e)
					retErr = e
				}
			}()
			return next(c)
		}
	}
}

func writeMapped(c *risego.Context, e *errs.Error) {
	// 走默认映射写出（保持与 handler 返回错误同一出口）
	c.Response().Abandon()
	_ = c.Error(e)
}

// RequestID 将请求 ID 写入 X-Request-Id 响应头（ID 由 App 自动生成）。
func RequestID() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			if rid := c.RequestID(); rid != "" {
				c.Response().Header().Set("X-Request-Id", rid)
			}
			return next(c)
		}
	}
}

// AccessLog 访问日志（总纲 §11.1 字段规范冻结）：
// 一请求一条；固定字段 time/level/msg/request_id/trace_id/method/path/
// status/duration_ms/user_id（认证后）；4xx Warn、5xx Error。
// 得益于 D09 缓冲模型，中间件可读取最终状态码。
func AccessLog(logger *slog.Logger) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			start := time.Now()
			err := next(c)
			status := c.Response().Status()
			l := logger.With(
				"request_id", c.RequestID(),
				"method", c.Request().Method,
				"path", c.Request().URL.Path,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
			if tid := c.TraceID(); tid != "" {
				l = l.With("trace_id", tid)
			}
			// error_code（总纲 §11.1，v1.4.0 E4）：next 返回 *errs.Error 时记录业务码
			var ee *errs.Error
			if errors.As(err, &ee) {
				l = l.With("error_code", ee.Code)
			}
			if p, ok := c.User().(*auth.Principal); ok && p != nil {
				l = l.With("user_id", p.ID)
			}
			switch {
			case errors.Is(err, context.Canceled):
				l.Info("access") // client_closed：文档 06 规定 Info 级别
			case status >= 500:
				l.Error("access")
			case status >= 400:
				l.Warn("access")
			default:
				l.Info("access")
			}
			return err
		}
	}
}

// WrapHTTP 标准库 http.Handler 转中间件（文档 03 §10.4）。
// v1.7.7：经 Context.ServeHTTP 直写（复制缓冲 Header、标记 committed 并
// 同步状态码供观测中间件读取），不再绕过安全头或导致重复写出。
func WrapHTTP(h http.Handler) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			c.ServeHTTP(h)
			return nil
		}
	}
}
