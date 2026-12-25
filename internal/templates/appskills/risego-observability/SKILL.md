# 可观测与日志指标（应用开发）

适用版本：v2.1.0+（risego）

## 模块用途
日志统一用标准库 `log/slog`（Starter 按 `config/log.yaml` 装配 JSON/Text）；请求内用 `ctx.Logger()`（自动携带 request_id/trace 字段）。HTTP 指标与链路追踪用 `metrics.New()` 与 `middleware.Trace`/`middleware.AccessLog`。

## 正确 API

```go
package demo

import (
	"log/slog"
	"net/http"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/middleware"
)

func SetupObservability(app *risego.App) *http.ServeMux {
	mt := metrics.New()
	app.Use(
		middleware.RequestID(),
		middleware.AccessLog(slog.Default()),
		middleware.Trace(),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/obs-check", func(ctx *risego.Context) error {
			ctx.Logger().InfoContext(ctx, "处理观测检查请求", "request_id", ctx.RequestID())
			return ctx.JSON(map[string]string{"trace": ctx.TraceID()})
		})
	})
	mux := http.NewServeMux()
	mux.Handle("/metrics", mt.Handler()) // Prometheus 指标端点（内网/鉴权保护，勿公网裸奔）
	return mux
}
```

## 常见反例
- 用 `fmt.Println` 打印生产日志（无级别/字段/请求关联，难被日志系统解析）。
- 把 `/metrics` 无鉴权直接暴露到公网。
- 日志中打印完整密码、token、身份证件号等敏感字段。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/metrics
- https://pkg.go.dev/github.com/baibanser/risego/v2/middleware
