package queue_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/queue"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type queueSpanSink struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
}

func (s *queueSpanSink) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	s.mu.Lock()
	s.spans = append(s.spans, spans...)
	s.mu.Unlock()
	return nil
}

func (s *queueSpanSink) Shutdown(context.Context) error { return nil }

func (s *queueSpanSink) snapshot() []sdktrace.ReadOnlySpan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sdktrace.ReadOnlySpan(nil), s.spans...)
}

func captureQueueTracer(t *testing.T) *queueSpanSink {
	t.Helper()
	sink := &queueSpanSink{}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(sink))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prev)
	})
	return sink
}

func queueSpanAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, kv := range span.Attributes() {
		if string(kv.Key) == key {
			return kv.Value.AsString()
		}
	}
	return ""
}

// R-13/ADR-044：Queue 投递生成 producer span，未显式 trace id 时从 span 传播。
func TestQueueOTelPublishSpan(t *testing.T) {
	sink := captureQueueTracer(t)
	fe := &traceSpecCapture{}
	ctx, parent := otel.Tracer("test").Start(context.Background(), "parent")
	defer parent.End()
	if err := queue.Dispatch(ctx, fe, noopJob{}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	wantTID := parent.SpanContext().TraceID().String()
	if fe.last.TraceID != wantTID {
		t.Fatalf("未显式 trace id 时应传播 span trace id: got %q want %q", fe.last.TraceID, wantTID)
	}
	var publishFound bool
	for _, sp := range sink.snapshot() {
		if sp.Name() == "queue.publish" && sp.SpanKind() == trace.SpanKindProducer {
			if queueSpanAttr(sp, "messaging.system") == "risego" &&
				queueSpanAttr(sp, "messaging.operation") == "publish" &&
				queueSpanAttr(sp, "messaging.destination.name") != "" &&
				sp.SpanContext().TraceID().String() == wantTID {
				publishFound = true
			}
		}
	}
	if !publishFound {
		t.Fatal("缺少 queue.publish producer span 或属性/链路不符")
	}

	// 投递失败时应记录错误状态
	feErr := &enqueueErrBackend{err: errors.New("enqueue boom")}
	if err := queue.Dispatch(context.Background(), feErr, noopJob{}); err == nil {
		t.Fatal("投递失败应返回错误")
	}
	var errFound bool
	for _, sp := range sink.snapshot() {
		if sp.Name() == "queue.publish" && sp.Status().Code == codes.Error {
			errFound = true
		}
	}
	if !errFound {
		t.Fatal("投递失败 span 应为 Error 状态")
	}
}
