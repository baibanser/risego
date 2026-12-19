package database

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// R-13/ADR-044：DB 查询/执行 OTel span（使用全局 TracerProvider；未安装 SDK 时为零开销 noop）。
func startDBSpan(ctx context.Context, op, table, sqlStr string) (context.Context, trace.Span) {
	ctx, span := otel.Tracer("risego").Start(ctx, "db."+op, trace.WithSpanKind(trace.SpanKindClient))
	if !span.IsRecording() {
		// noop / 未采样：跳过属性切片构造与 SQL 截断，保持零分配快路径。
		return ctx, span
	}
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", op),
	}
	if table != "" {
		attrs = append(attrs, attribute.String("db.sql.table", table))
	}
	if sqlStr != "" {
		if len(sqlStr) > 1024 {
			sqlStr = sqlStr[:1024] + "..."
		}
		attrs = append(attrs, attribute.String("db.statement", sqlStr))
	}
	span.SetAttributes(attrs...)
	return ctx, span
}

func endDBSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
