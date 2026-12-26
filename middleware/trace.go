package middleware

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/baibanser/risego/v2"
)

// Trace OTel 追踪中间件（总纲 §11.3）：
// TracerProvider 经 otel.SetTracerProvider 在 bootstrap 安装（采样率/错误
// 强制采样由 SDK Sampler 决定）；trace_id 在 handler 期间即可注入日志上下文，
// 并写入 X-Trace-Id 响应头；handler 返回错误时 span 记录错误并置 Error 状态。
func Trace() risego.Middleware {
	tracer := otel.Tracer("risego")
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			name := c.Request().Method + " " + c.RoutePattern()
			// v1.7.7：提取 W3C traceparent 接入上游链路（跨服务传播）；无效/缺失时新建根 span。
			parent := propagation.TraceContext{}.Extract(c.Context, propagation.HeaderCarrier(c.Request().Header))
			ctx, span := tracer.Start(parent, name, trace.WithSpanKind(trace.SpanKindServer))
			restore := c.SetContext(ctx)
			defer restore()
			defer span.End()

			// span 创建即可取到 trace_id：handler 期间注入日志上下文与响应头（总纲 §11.3）
			if sc := span.SpanContext(); sc.IsValid() {
				tid := sc.TraceID().String()
				c.SetTraceID(tid)
				c.Response().Header().Set("X-Trace-Id", tid)
			}

			err := next(c)
			span.SetAttributes(
				attribute.Int("http.status_code", c.Response().Status()),
				attribute.String("http.method", c.Request().Method),
				attribute.String("http.route", c.RoutePattern()),
			)
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			} else if c.Response().Status() >= 500 {
				span.SetStatus(codes.Error, "server error")
			}
			return err
		}
	}
}
