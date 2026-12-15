package queue_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
	"github.com/baibanser/risego/queue"
)

// ---- fake Backend（脚本化，不碰 DB） ----

type fakeBackend struct {
	mu          sync.Mutex
	claimSeq    []*queue.Claimed // 按序返回；耗尽后返回 nil
	completeIDs []string
	failed      []fakeFail
	requeueN    int64
}

type fakeFail struct {
	id      string
	attempt int
	errText string
}

func (f *fakeBackend) Ensure(ctx context.Context) error                       { return nil }
func (f *fakeBackend) Enqueue(ctx context.Context, s queue.EnqueueSpec) error { return nil }
func (f *fakeBackend) Complete(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.completeIDs = append(f.completeIDs, id)
	return nil
}
func (f *fakeBackend) Fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failed = append(f.failed, fakeFail{c.ID, nextAttempt, lastErr})
	return nil
}
func (f *fakeBackend) RequeueExpired(ctx context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requeueN++
	return 0, nil
}
func (f *fakeBackend) Failed(ctx context.Context, limit int) ([]queue.FailedJob, error) {
	return nil, nil
}
func (f *fakeBackend) RetryFailed(ctx context.Context, ids []string) (int64, error) { return 0, nil }
func (f *fakeBackend) Lag(ctx context.Context) (float64, error)                     { return 0, nil }

func (f *fakeBackend) Claim(ctx context.Context, lease time.Duration) (*queue.Claimed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.claimSeq) == 0 {
		return nil, nil
	}
	c := f.claimSeq[0]
	f.claimSeq = f.claimSeq[1:]
	return c, nil
}

func (f *fakeBackend) snapshot() (complete []string, failed []fakeFail) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.completeIDs...), append([]fakeFail(nil), f.failed...)
}

// ---- 工具 ----

type okJob struct{ marker *[]string }

func (j okJob) Name() string { return "ok" }
func (j okJob) Handle(ctx context.Context) error {
	*j.marker = append(*j.marker, "ran")
	return nil
}

type boomJob struct{}

func (boomJob) Name() string                     { return "boom" }
func (boomJob) Handle(ctx context.Context) error { return errors.New("boom") }

type panicJob struct{}

func (panicJob) Name() string                     { return "panic" }
func (panicJob) Handle(ctx context.Context) error { panic("kaboom") }

// runWorker 启动 worker 并等待 fake backend 脚本消费完。
func runWorker(t *testing.T, b *fakeBackend, handlers queue.HandlerRegistry) *fakeBackend {
	t.Helper()
	w := queue.NewWorker(b, handlers,
		queue.WithPollInterval(5*time.Millisecond),
		queue.WithLease(5*time.Second),
		queue.WithMetrics(metrics.New()),
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	// 等待脚本消费完（Claim 耗尽 + Complete/Fail 落账）
	deadline := time.Now().Add(2 * time.Second)
	target := claimScriptLen(b)
	for time.Now().Before(deadline) {
		complete, failed := b.snapshot()
		if len(complete)+len(failed) >= target {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
	return b
}

// claimScriptLen 记录初始脚本长度（Claim 消费后切片缩短，需在启动前记录）。
var scriptLens = map[*fakeBackend]int{}
var scriptMu sync.Mutex

func claimScriptLen(b *fakeBackend) int {
	scriptMu.Lock()
	defer scriptMu.Unlock()
	return scriptLens[b]
}

func setScript(b *fakeBackend, cs []*queue.Claimed) {
	b.mu.Lock()
	b.claimSeq = cs
	b.mu.Unlock()
	scriptMu.Lock()
	scriptLens[b] = len(cs)
	scriptMu.Unlock()
}

// ---- 用例 ----

// QUEUE-01 审计发现：WithMetrics 未提供时 worker 不应 nil deref。
func TestWorkerUnitWithoutMetrics(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "m1", Name: "ok", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 5},
		{ID: "m2", Name: "boom", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 5},
	})
	var ran []string
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"ok":   func(p []byte) (queue.Job, error) { return okJob{marker: &ran}, nil },
		"boom": func(p []byte) (queue.Job, error) { return boomJob{}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(5*time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		complete, failed := b.snapshot()
		if len(complete)+len(failed) >= 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker 未退出")
	}
	complete, failed := b.snapshot()
	if len(complete) != 1 || len(failed) != 1 || len(ran) != 1 {
		t.Fatalf("无 metrics 时处理异常: complete=%v failed=%v ran=%v", complete, failed, ran)
	}
}

// 成功处理 → Complete。
func TestWorkerUnitSuccess(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "1", Name: "ok", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 5},
	})
	var ran []string
	b2 := runWorker(t, b, queue.HandlerRegistry{
		"ok": func(p []byte) (queue.Job, error) { return okJob{marker: &ran}, nil },
	})
	complete, failed := b2.snapshot()
	if len(complete) != 1 || complete[0] != "1" {
		t.Fatalf("应 Complete 恰一次: %v", complete)
	}
	if len(failed) != 0 {
		t.Fatalf("不应 Fail: %v", failed)
	}
	if len(ran) != 1 {
		t.Fatalf("handler 应执行一次: %v", ran)
	}
}

// handler 返回 error → Fail（attempts+1 + 错误文本）。
func TestWorkerUnitRetry(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "2", Name: "boom", Payload: []byte("{}"), Attempts: 1, MaxAttempts: 5},
	})
	b2 := runWorker(t, b, queue.HandlerRegistry{
		"boom": func(p []byte) (queue.Job, error) { return boomJob{}, nil },
	})
	_, failed := b2.snapshot()
	if len(failed) != 1 {
		t.Fatalf("应 Fail 一次: %v", failed)
	}
	if failed[0].attempt != 2 {
		t.Fatalf("nextAttempt 应为 attempts+1: %+v", failed[0])
	}
	if !strings.Contains(failed[0].errText, "boom") {
		t.Fatalf("错误文本应透传: %+v", failed[0])
	}
}

// unknown handler → Fail 携带「未注册的任务处理器」。
func TestWorkerUnitUnknownHandler(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "3", Name: "ghost", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 5},
	})
	b2 := runWorker(t, b, queue.HandlerRegistry{}) // 空 registry
	_, failed := b2.snapshot()
	if len(failed) != 1 || !strings.Contains(failed[0].errText, "未注册的任务处理器") {
		t.Fatalf("unknown handler 应 Fail: %+v", failed)
	}
}

// registry 构造失败 → Fail 携带「payload 还原失败」。
func TestWorkerUnitRegistryError(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "5", Name: "ok", Payload: []byte("junk"), Attempts: 0, MaxAttempts: 5},
	})
	b2 := runWorker(t, b, queue.HandlerRegistry{
		"ok": func(p []byte) (queue.Job, error) {
			return nil, errors.New("bad payload shape")
		},
	})
	_, failed := b2.snapshot()
	if len(failed) != 1 || !strings.Contains(failed[0].errText, "payload 还原失败") {
		t.Fatalf("registry 失败应 Fail: %+v", failed)
	}
}

// handler panic → 恢复并 Fail（不炸进程）。
func TestWorkerUnitPanic(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "6", Name: "panic", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 3},
	})
	b2 := runWorker(t, b, queue.HandlerRegistry{
		"panic": func(p []byte) (queue.Job, error) { return panicJob{}, nil },
	})
	_, failed := b2.snapshot()
	if len(failed) != 1 || !strings.Contains(failed[0].errText, "panic") {
		t.Fatalf("panic 应恢复并 Fail: %+v", failed)
	}
}

// ctx cancel → Run 返回（优雅停机），RequeueExpired 被周期调用。
func TestWorkerUnitGracefulShutdown(t *testing.T) {
	b := &fakeBackend{}
	w := queue.NewWorker(b, queue.HandlerRegistry{},
		queue.WithPollInterval(5*time.Millisecond),
		queue.WithMetrics(metrics.New()),
	)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 应干净返回: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel 后 Run 应退出")
	}
	if b.requeueN == 0 {
		t.Fatal("RequeueExpired 应被周期调用")
	}
}

// ---- v1.6.1（ADR-024）新增：Fencing、参数校验、重复 Run、注册表快照 ----

type fencedFakeBackend struct {
	*fakeBackend
	mu          sync.Mutex
	completed   []queue.Claimed
	failedClaim []queue.Claimed
	completeErr error
}

func (f *fencedFakeBackend) CompleteClaimed(ctx context.Context, c queue.Claimed) error {
	f.mu.Lock()
	f.completed = append(f.completed, c)
	err := f.completeErr
	f.mu.Unlock()
	return err
}

func (f *fencedFakeBackend) FailClaimed(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	f.mu.Lock()
	f.failedClaim = append(f.failedClaim, c)
	f.mu.Unlock()
	return nil
}

func (f *fencedFakeBackend) completedSnapshot() []queue.Claimed {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]queue.Claimed(nil), f.completed...)
}

func TestWorkerUnitFencedUsesClaimToken(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "f1", Name: "ok", Payload: []byte("{}"), ClaimToken: "tok-1", MaxAttempts: 5},
	})
	fb := &fencedFakeBackend{fakeBackend: b}
	var ran []string
	w := queue.NewWorker(fb, queue.HandlerRegistry{
		"ok": func(p []byte) (queue.Job, error) { return okJob{marker: &ran}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(5*time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(fb.completedSnapshot()) == 0 {
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run 应干净返回: %v", err)
	}
	completed := fb.completedSnapshot()
	if len(completed) != 1 || completed[0].ClaimToken != "tok-1" {
		t.Fatalf("应通过 CompleteClaimed 携带租约 token: %+v", completed)
	}
}

func TestWorkerUnitStaleLeaseConflictIgnored(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "f2", Name: "ok", Payload: []byte("{}"), ClaimToken: "tok-old", MaxAttempts: 5},
	})
	fb := &fencedFakeBackend{
		fakeBackend: b,
		completeErr: errs.NewError("conflict", "queue: 租约已失效"),
	}
	w := queue.NewWorker(fb, queue.HandlerRegistry{
		"ok": func(p []byte) (queue.Job, error) { return okJob{marker: new([]string)}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(5*time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(fb.completedSnapshot()) == 0 {
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("租约失效应记 warn 并视为已处理，不应中断 Worker: %v", err)
	}
	if len(fb.completedSnapshot()) != 1 {
		t.Fatal("应调用 CompleteClaimed")
	}
}

func TestWorkerUnitRejectsInvalidOptions(t *testing.T) {
	handler := queue.HandlerRegistry{}
	cases := []struct {
		name string
		w    *queue.Worker
	}{
		{"nil backend", queue.NewWorker(nil, handler)},
		{"concurrency zero", queue.NewWorker(&fakeBackend{}, handler, queue.WithConcurrency(0))},
		{"lease zero", queue.NewWorker(&fakeBackend{}, handler, queue.WithLease(0))},
		{"poll zero", queue.NewWorker(&fakeBackend{}, handler, queue.WithPollInterval(0))},
	}
	for _, tc := range cases {
		err := tc.w.Run(context.Background())
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s: 应返回 invalid_argument，实际 %v", tc.name, err)
		}
	}
}

type signalBackend struct {
	fakeBackend
	once    sync.Once
	started chan struct{}
}

func (s *signalBackend) RequeueExpired(ctx context.Context) (int64, error) {
	s.once.Do(func() { close(s.started) })
	return 0, nil
}

func TestWorkerUnitSecondRunRejected(t *testing.T) {
	b := &signalBackend{started: make(chan struct{})}
	w := queue.NewWorker(b, queue.HandlerRegistry{}, queue.WithPollInterval(5*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstDone := make(chan error, 1)
	go func() { firstDone <- w.Run(ctx) }()
	select {
	case <-b.started:
	case <-time.After(2 * time.Second):
		t.Fatal("第一个 Run 未启动")
	}
	err := w.Run(context.Background())
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 Run 应返回 conflict: %v", err)
	}
	cancel()
	if err := <-firstDone; err != nil {
		t.Fatalf("首个 Run 应正常退出: %v", err)
	}
}

func TestWorkerUnitSnapshotsHandlers(t *testing.T) {
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "h1", Name: "ok", Payload: []byte("{}"), MaxAttempts: 5},
	})
	handlers := queue.HandlerRegistry{
		"ok": func(p []byte) (queue.Job, error) { return okJob{marker: new([]string)}, nil },
	}
	w := queue.NewWorker(b, handlers, queue.WithPollInterval(5*time.Millisecond))
	// 构造后修改调用方 map：Worker 应使用构造时快照
	delete(handlers, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		complete, failed := b.snapshot()
		if len(complete)+len(failed) >= 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	complete, failed := b.snapshot()
	if len(complete) != 1 || len(failed) != 0 {
		t.Fatalf("修改原 handlers 不应影响 Worker 快照: complete=%v failed=%v", complete, failed)
	}
}
