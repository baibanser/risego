package queue_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/queue"
)

type badJSONJob struct {
	Bad func() `json:"bad"`
}

func (badJSONJob) Name() string                 { return "bad_json" }
func (badJSONJob) Handle(context.Context) error { return nil }

type enqueueErrBackend struct {
	fakeBackend
	err error
}

func (e *enqueueErrBackend) Enqueue(ctx context.Context, spec queue.EnqueueSpec) error {
	return e.err
}

// v1.7.11：Dispatch/DispatchTx 序列化与依赖校验、选项/默认值边界。
func TestCoverDispatchValidationAndOptions(t *testing.T) {
	ctx := context.Background()
	if err := queue.Dispatch(ctx, &fakeBackend{}, badJSONJob{}); err == nil {
		t.Fatal("不可序列化 job 应报错")
	}
	if err := queue.Dispatch(ctx, &enqueueErrBackend{err: errors.New("down")}, noopJob{}); err == nil {
		t.Fatal("backend Enqueue 错误应返回")
	}
	if err := queue.DispatchTx(ctx, nil, noopJob{}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil tx 应 invalid: %v", err)
	}
	if err := queue.DispatchTx(ctx, &database.Tx{}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil job 应 invalid: %v", err)
	}
	// 选项应被 Dispatch 传给 Backend
	fe := &traceSpecCapture{}
	if err := queue.Dispatch(ctx, fe, noopJob{}, queue.Delay(time.Hour), queue.MaxAttempts(7), queue.Priority(3)); err != nil {
		t.Fatalf("Dispatch options: %v", err)
	}
	if fe.last.MaxAttempts != 7 || fe.last.Priority != 3 || !fe.last.RunAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("Dispatch 选项未生效: %+v", fe.last)
	}
	if err := queue.Dispatch(ctx, fe, noopJob{}, queue.Unique("u1")); err != nil || fe.last.UniqueKey != "u1" {
		t.Fatalf("Unique 选项未生效: %+v err=%v", fe.last, err)
	}
}

// v1.7.11：Worker 选项、日志、Lag 采集与 backend 错误分支。
func TestCoverWorkerOptionsAndLag(t *testing.T) {
	var buf strings.Builder
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m := metrics.New()
	fe := &fakeBackend{}
	w := queue.NewWorker(fe, queue.HandlerRegistry{}, queue.WithLogger(logger), queue.WithMetrics(m),
		queue.WithConcurrency(1), queue.WithLease(time.Second), queue.WithLeaseRenewal(false),
		queue.WithLagMetrics("q", 5*time.Millisecond), queue.WithPollInterval(5*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Worker 未退出")
	}
	if _, err := w.Failed(ctx, 5); err != nil {
		t.Fatalf("Failed: %v", err)
	}
	if _, err := w.RetryFailed(ctx, nil); err != nil {
		t.Fatalf("RetryFailed: %v", err)
	}
	// RequeueExpired 错误触发 logError 分支
	w2 := queue.NewWorker(&errBackend{fakeBackend: &fakeBackend{}}, queue.HandlerRegistry{},
		queue.WithPollInterval(5*time.Millisecond), queue.WithLogger(logger))
	ctx2, cancel2 := context.WithCancel(ctx)
	done2 := make(chan error, 1)
	go func() { done2 <- w2.Run(ctx2) }()
	time.Sleep(20 * time.Millisecond)
	cancel2()
	if err := <-done2; err != nil {
		t.Fatalf("Run2: %v", err)
	}
}

type errBackend struct {
	*fakeBackend
}

func (e *errBackend) RequeueExpired(context.Context) (int64, error) {
	return 0, errors.New("requeue fail")
}

func (e *errBackend) Claim(context.Context, time.Duration) (*queue.Claimed, error) {
	return nil, errors.New("claim fail")
}

// v1.7.11：nil 连接池上 PostgresBackend 的错误路径与 EnsureTables/EnqueueTx 边界。
func TestCoverPostgresBackendErrorPaths(t *testing.T) {
	ctx := context.Background()
	db := database.New(nil)
	b := queue.NewPostgresBackend(db)
	if err := b.Ensure(ctx); err == nil {
		t.Fatal("nil pool EnsureTables 应报错")
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "x", Payload: []byte("{}"), RunAt: time.Now()}); err == nil {
		t.Fatal("nil pool Enqueue 应报错")
	}
	// 带 UniqueKey 的原生 SQL 路径同样返回错误
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "x", Payload: []byte("{}"), RunAt: time.Now(), UniqueKey: "u"}); err == nil {
		t.Fatal("nil pool Unique Enqueue 应报错")
	}
	if _, err := b.Claim(ctx, time.Second); err == nil {
		t.Fatal("nil pool Claim 应报错")
	}
	if err := b.Complete(ctx, "1"); err == nil {
		t.Fatal("nil pool Complete 应报错")
	}
	if err := b.CompleteClaimed(ctx, queue.Claimed{ID: "1", ClaimToken: "t"}); err == nil {
		t.Fatal("nil pool CompleteClaimed 应报错")
	}
	if err := b.RenewLease(ctx, queue.Claimed{ID: "1", ClaimToken: "t"}, time.Second); err == nil {
		t.Fatal("nil pool RenewLease 应报错")
	}
	if err := b.Fail(ctx, queue.Claimed{ID: "1"}, 2, time.Now(), "e"); err == nil {
		t.Fatal("nil pool Fail 应报错")
	}
	if err := b.FailClaimed(ctx, queue.Claimed{ID: "1", ClaimToken: "t", MaxAttempts: 1}, 2, time.Now(), "e"); err == nil {
		t.Fatal("nil pool FailClaimed 应报错")
	}
	if _, err := b.RequeueExpired(ctx); err == nil {
		t.Fatal("nil pool RequeueExpired 应报错")
	}
	if rows, err := b.Failed(ctx, 1); err != nil || len(rows) != 0 {
		// Failed 在查询错误时返回 error；nil pool 查库失败应返回错误
		if err == nil {
			t.Fatalf("nil pool Failed 应报错: %+v", rows)
		}
	}
	if _, err := b.RetryFailed(ctx, []string{"1"}); err == nil {
		t.Fatal("nil pool RetryFailed 应报错")
	}
	if _, err := b.Lag(ctx); err == nil {
		t.Fatal("nil pool Lag 应报错")
	}
	// RetryFailed 空列表短路
	if n, err := b.RetryFailed(ctx, nil); err != nil || n != 0 {
		t.Fatalf("空重投应 (0,nil): %d %v", n, err)
	}
}
