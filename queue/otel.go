package queue

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// R-13/ADR-044：Queue 投递/消费 OTel span（全局 TracerProvider；未安装 SDK 时为 noop）。
func startQueuePublishSpan(ctx context.Context, name string) (context.Context, trace.Span) {
	ctx, span := otel.Tracer("risego").Start(ctx, "queue.publish", trace.WithSpanKind(trace.SpanKindProducer))
	if !span.IsRecording() {
		// noop / 未采样：跳过属性构造，保持零开销快路径（N-04/ADR-055）。
		return ctx, span
	}
	span.SetAttributes(
		attribute.String("messaging.system", "risego"),
		attribute.String("messaging.operation", "publish"),
		attribute.String("messaging.destination.name", name),
	)
	return ctx, span
}

func startQueueProcessSpan(ctx context.Context, name, id, traceID string, attempts int) (context.Context, trace.Span) {
	ctx, span := otel.Tracer("risego").Start(ctx, "queue.process", trace.WithSpanKind(trace.SpanKindConsumer))
	if !span.IsRecording() {
		return ctx, span
	}
	attrs := []attribute.KeyValue{
		attribute.String("messaging.system", "risego"),
		attribute.String("messaging.operation", "process"),
		attribute.String("messaging.destination.name", name),
		attribute.String("messaging.message.id", id),
		attribute.Int("messaging.message.attempt", attempts),
	}
	if traceID != "" {
		attrs = append(attrs, attribute.String("risego.queue.trace_id", traceID))
	}
	span.SetAttributes(attrs...)
	return ctx, span
}

func endQueueSpan(span trace.Span, err error) {
	if err != nil && span.IsRecording() {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

func recordQueueSpanError(span trace.Span, err error) {
	if err == nil || !span.IsRecording() {
		return
	}
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

func setQueueSpanResult(span trace.Span, result string) {
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String("risego.queue.result", result))
}
