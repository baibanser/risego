package queue_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/queue"
	"go.opentelemetry.io/otel/codes"
)

func quietWorkerLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// RG20-042：HandlerRegistry 构造器 panic 不得击穿 worker 进程；记失败归档并继续处理后续任务。
func TestWorkerBuilderPanicRecovered(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "bad-1", Name: "badbuild", Payload: []byte("junk"), Attempts: 0, MaxAttempts: 3},
		{ID: "ok-2", Name: "okjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 1},
	})
	m := metrics.New()
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"badbuild": func([]byte) (queue.Job, error) { panic("bad payload shape") },
		"okjob":    func([]byte) (queue.Job, error) { return metricsOKJob{}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second),
		queue.WithLogger(quietWorkerLogger()), queue.WithMetrics(m))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		complete, failed := b.snapshot()
		if len(complete)+len(failed) >= 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run 应正常返回: %v", err)
	}
	complete, failed := b.snapshot()
	if len(complete) != 1 || complete[0] != "ok-2" {
		t.Fatalf("构造器 panic 后应继续完成后续任务: complete=%v", complete)
	}
	if len(failed) != 1 || failed[0].id != "bad-1" || failed[0].attempt != 3 ||
		!strings.Contains(failed[0].errText, "payload 还原失败") || !strings.Contains(failed[0].errText, "panic") {
		t.Fatalf("构造器 panic 应按 payload 还原失败直接归档: %+v", failed)
	}
}

// RG20-042：构造器返回 nil Job 也按还原失败处理（不 nil deref/不重试）。
func TestWorkerBuilderNilJobRejected(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "nil-1", Name: "niljob", Payload: []byte("{}"), MaxAttempts: 4},
	})
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"niljob": func([]byte) (queue.Job, error) { return nil, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second), queue.WithLogger(quietWorkerLogger()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, failed := b.snapshot()
		if len(failed) > 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	_, failed := b.snapshot()
	if len(failed) != 1 || failed[0].attempt != 4 || !strings.Contains(failed[0].errText, "nil Job") {
		t.Fatalf("nil Job 应归档: %+v", failed)
	}
}

// RG20-042：未知处理器/还原失败的 queue.process span 必须标记 result=failed 与 Error 状态。
func TestWorkerFailureSpanObservability(t *testing.T) {
	sink := captureQueueTracer(t)
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "unknown-1", Name: "ghost", Payload: []byte("{}"), MaxAttempts: 1},
		{ID: "build-1", Name: "badbuild", Payload: []byte("x"), MaxAttempts: 1},
	})
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"badbuild": func([]byte) (queue.Job, error) { panic("boom builder") },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second), queue.WithLogger(quietWorkerLogger()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, failed := b.snapshot()
		if len(failed) >= 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	found := 0
	for _, sp := range sink.snapshot() {
		if sp.Name() != "queue.process" {
			continue
		}
		if queueSpanAttr(sp, "risego.queue.result") == "failed" && sp.Status().Code == codes.Error {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("两条终态失败应各产生 result=failed/Error 的 process span，实际 %d", found)
	}
}

// RG20-042：续期协程必须在 process/Run 返回前取消并 join，避免停机后遗留 goroutine。
type joinRenewBackend struct {
	*fakeBackend
	entered  chan struct{}
	finished chan struct{}
	enterOne sync.Once
	finish   sync.Once
}

func (b *joinRenewBackend) RenewLease(ctx context.Context, c queue.Claimed, lease time.Duration) error {
	b.enterOne.Do(func() { close(b.entered) })
	<-ctx.Done()
	// 模拟取消后仍有收尾工作：Worker 必须等待续期协程完全退出。
	time.Sleep(30 * time.Millisecond)
	b.finish.Do(func() { close(b.finished) })
	return ctx.Err()
}

type waitRenewEnteredJob struct {
	entered chan struct{}
}

func (waitRenewEnteredJob) Name() string { return "wait_renew" }
func (j waitRenewEnteredJob) Handle(ctx context.Context) error {
	select {
	case <-j.entered:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestWorkerRenewalGoroutineJoinedBeforeRunReturns(t *testing.T) {
	fb := &fakeBackend{}
	setScript(fb, []*queue.Claimed{
		{ID: "join-1", Name: "wait_renew", Payload: []byte("{}"), ClaimToken: "tok-join", MaxAttempts: 5},
	})
	rb := &joinRenewBackend{
		fakeBackend: fb,
		entered:     make(chan struct{}),
		finished:    make(chan struct{}),
	}
	w := queue.NewWorker(rb, queue.HandlerRegistry{
		"wait_renew": func([]byte) (queue.Job, error) {
			return waitRenewEnteredJob{entered: rb.entered}, nil
		},
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(60*time.Millisecond),
		queue.WithShutdownTimeout(time.Second), queue.WithLogger(quietWorkerLogger()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		complete, _ := fb.snapshot()
		if len(complete) > 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未退出")
	}
	select {
	case <-rb.finished:
	default:
		t.Fatal("Run 返回时续期协程尚未退出（存在遗留 goroutine）")
	}
}

// RG20-042：Worker 停机后可重新运行（running 状态复位），并再次消费任务。
func TestWorkerReusableAfterStop(t *testing.T) {
	b := &fakeBackend{}
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"okjob": func([]byte) (queue.Job, error) { return metricsOKJob{}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(time.Second), queue.WithLogger(quietWorkerLogger()))

	for round := 0; round < 2; round++ {
		id := "reuse-" + string(rune('a'+round))
		setScript(b, []*queue.Claimed{
			{ID: id, Name: "okjob", Payload: []byte("{}"), MaxAttempts: 1},
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- w.Run(ctx) }()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			complete, _ := b.snapshot()
			if len(complete) >= round+1 {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("第 %d 轮 Run: %v", round, err)
		}
	}
	complete, _ := b.snapshot()
	if len(complete) != 2 || complete[0] != "reuse-a" || complete[1] != "reuse-b" {
		t.Fatalf("重启后消费结果异常: %v", complete)
	}
}

// RG20-042：Dispatch/DispatchTx 对 MaxAttempts <= 0 显式拒绝（避免生成不可能重试的任务）。
func TestDispatchRejectsNonPositiveMaxAttempts(t *testing.T) {
	ctx := context.Background()
	var called atomic.Int32
	backend := &rejectEnqueueBackend{fakeBackend: &fakeBackend{}, called: &called}
	for _, n := range []int{0, -1} {
		if err := queue.Dispatch(ctx, backend, noopJob{}, queue.MaxAttempts(n)); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("Dispatch MaxAttempts(%d) 应 invalid_argument: %v", n, err)
		}
		if err := queue.DispatchTx(ctx, &database.Tx{}, noopJob{}, queue.MaxAttempts(n)); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("DispatchTx MaxAttempts(%d) 应 invalid_argument: %v", n, err)
		}
	}
	if called.Load() != 0 {
		t.Fatalf("非法 MaxAttempts 不得触达 Enqueue: %d", called.Load())
	}
}

type rejectEnqueueBackend struct {
	*fakeBackend
	called *atomic.Int32
}

func (b *rejectEnqueueBackend) Enqueue(context.Context, queue.EnqueueSpec) error {
	b.called.Add(1)
	return nil
}
