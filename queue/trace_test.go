package queue_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/queue"
)

// ---- v1.4.0 E2：trace 贯穿单测（PG 真库链路见 integration_test.go）----

type traceSpecCapture struct {
	fakeBackend
	last queue.EnqueueSpec
}

func (f *traceSpecCapture) Enqueue(ctx context.Context, spec queue.EnqueueSpec) error {
	f.last = spec
	return nil
}

func TestDispatchWithTraceID(t *testing.T) {
	fe := &traceSpecCapture{}
	if err := queue.Dispatch(context.Background(), fe, noopJob{}, queue.WithTraceID("tid-123")); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if fe.last.TraceID != "tid-123" {
		t.Fatalf("EnqueueSpec.TraceID=%q, want tid-123", fe.last.TraceID)
	}
}

func TestDispatchWithoutTraceID(t *testing.T) {
	fe := &traceSpecCapture{}
	if err := queue.Dispatch(context.Background(), fe, noopJob{}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if fe.last.TraceID != "" {
		t.Fatalf("未指定 trace 应为空: %q", fe.last.TraceID)
	}
}

func TestTraceIDFromCtx(t *testing.T) {
	ctx := queue.WithTraceIDValue(context.Background(), "tid-abc")
	tid, ok := queue.TraceIDFrom(ctx)
	if !ok || tid != "tid-abc" {
		t.Fatalf("TraceIDFrom=%q %v", tid, ok)
	}
	if tid, ok := queue.TraceIDFrom(context.Background()); ok || tid != "" {
		t.Fatalf("无 trace ctx 应 (\"\", false): %q %v", tid, ok)
	}
}

func TestWithTraceIDValueEmptyNoop(t *testing.T) {
	// 空 tid 不注入（直通返回原 ctx）
	if ctx := queue.WithTraceIDValue(context.Background(), ""); ctx == nil {
		t.Fatal("空 tid 应直通原 ctx")
	}
}
