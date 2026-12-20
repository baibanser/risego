package middleware

import (
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/metrics"
)

// Metrics HTTP 指标中间件（总纲 §11.2）：
// risego_http_requests_total / risego_http_request_duration_seconds /
// risego_http_inflight_requests；route 标签为路由模板（防高基数）。
func Metrics(m *metrics.Metrics) risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			m.IncInflight()
			defer m.DecInflight() // v1.7.4：panic 路径也不泄漏 inflight 计数
			start := time.Now()
			err := next(c)
			m.ObserveHTTP(c.Request().Method, c.RoutePattern(), c.Response().Status(), time.Since(start))
			return err
		}
	}
}
