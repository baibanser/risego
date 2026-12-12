// Package queue 内部：trace 贯穿通道的 ctx 键（v1.4.0 E2）。
package queue

import "context"

type traceIDKey struct{}

// WithTraceIDValue worker 认领后把 Claimed.TraceID 注入 job ctx
// （worker.process 内部使用；导出供测试与高级场景模拟贯穿链路）。
func WithTraceIDValue(ctx context.Context, tid string) context.Context {
	if tid == "" {
		return ctx
	}
	return context.WithValue(ctx, traceIDKey{}, tid)
}

// TraceIDFrom 从 job 的 ctx 读取 trace id（v1.4.0 E2 贯穿终点）：
// Dispatch 侧经 queue.WithTraceID(tid) 投递（PG 后端落 rise_jobs.trace_id），
// worker 认领后注入 Handle 的 ctx——Job 内可继续透传给下游（HTTP/DB）。
// 无 trace 的任务返回 ("", false)。
func TraceIDFrom(ctx context.Context) (string, bool) {
	tid, ok := ctx.Value(traceIDKey{}).(string)
	if !ok || tid == "" {
		return "", false
	}
	return tid, true
}
