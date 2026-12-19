package queue

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type queueInternalSpanSink struct{ spans []sdktrace.ReadOnlySpan }

func (s *queueInternalSpanSink) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	s.spans = append(s.spans, spans...)
	return nil
}
func (s *queueInternalSpanSink) Shutdown(context.Context) error { return nil }

// 覆盖 queue OTel span 辅助：发布/消费 span 属性、成功/错误结束与结果标注。
func TestQueueOTelSpanHelpers(t *testing.T) {
	sink := &queueInternalSpanSink{}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(sink))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer func() { _ = tp.Shutdown(context.Background()); otel.SetTracerProvider(prev) }()

	ctx, pub := startQueuePublishSpan(context.Background(), "send_mail")
	endQueueSpan(pub, errors.New("publish fail"))
	_ = ctx

	_, pspan := startQueueProcessSpan(context.Background(), "send_mail", "job-1", "tid-1", 2)
	setQueueSpanResult(pspan, "retry")
	recordQueueSpanError(pspan, nil)
	recordQueueSpanError(pspan, errors.New("job fail"))
	endQueueSpan(pspan, nil)
	endQueueSpan(pspan, errors.New("outer fail"))

	if len(sink.spans) < 2 {
		t.Fatalf("span 数量不足: %d", len(sink.spans))
	}
	if sink.spans[0].Status().Code != codes.Error {
		t.Fatal("发布失败 span 应为 Error")
	}
	if sink.spans[1].Name() != "queue.process" || sink.spans[1].Status().Code != codes.Error {
		t.Fatalf("process span 不符: name=%s status=%v", sink.spans[1].Name(), sink.spans[1].Status())
	}
	var hasResult, hasTraceAttr bool
	for _, kv := range sink.spans[1].Attributes() {
		if kv.Key == attribute.Key("risego.queue.result") && kv.Value.AsString() == "retry" {
			hasResult = true
		}
		if kv.Key == attribute.Key("risego.queue.trace_id") && kv.Value.AsString() == "tid-1" {
			hasTraceAttr = true
		}
	}
	if !hasResult || !hasTraceAttr {
		t.Fatalf("process span 属性缺失: result=%v trace=%v", hasResult, hasTraceAttr)
	}
}

// N-04：noop/非 recording TracerProvider 下走快路径，helper 不 panic 且 span 不 recording。
func TestQueueOTelNoopFastPath(t *testing.T) {
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(trace.NewNoopTracerProvider())
	defer otel.SetTracerProvider(prev)

	ctx, pub := startQueuePublishSpan(context.Background(), "send_mail")
	if pub.IsRecording() {
		t.Fatal("noop provider 下 publish span 不应 recording")
	}
	setQueueSpanResult(pub, "enqueued")
	recordQueueSpanError(pub, errors.New("publish fail"))
	endQueueSpan(pub, errors.New("publish fail"))

	_, proc := startQueueProcessSpan(ctx, "send_mail", "job-1", "tid-1", 1)
	if proc.IsRecording() {
		t.Fatal("noop provider 下 process span 不应 recording")
	}
	setQueueSpanResult(proc, "retry")
	recordQueueSpanError(proc, errors.New("job fail"))
	endQueueSpan(proc, nil)
}
