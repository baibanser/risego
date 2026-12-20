package queue_test

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/queue"
)

// metricsOKJob 无状态成功任务（不复用依赖指针的 okJob）。
type metricsOKJob struct{}

func (metricsOKJob) Name() string                 { return "okjob" }
func (metricsOKJob) Handle(context.Context) error { return nil }

// 队列指标 result 取值域（docs/observability.md）：
// 成功 → done；未达上限的失败 → retry；达到上限归档 → failed。
func TestWorkerMetricsResultLabels(t *testing.T) {
	m := metrics.New()
	b := &fakeBackend{}
	setScript(b, []*queue.Claimed{
		{ID: "1", Name: "okjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 1},
		{ID: "2", Name: "termjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 1},
		{ID: "3", Name: "retryjob", Payload: []byte("{}"), Attempts: 0, MaxAttempts: 3},
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := queue.NewWorker(b, queue.HandlerRegistry{
		"okjob":    func([]byte) (queue.Job, error) { return metricsOKJob{}, nil },
		"termjob":  func([]byte) (queue.Job, error) { return boomJob{}, nil },
		"retryjob": func([]byte) (queue.Job, error) { return boomJob{}, nil },
	}, queue.WithPollInterval(5*time.Millisecond), queue.WithLease(5*time.Second),
		queue.WithLogger(logger), queue.WithMetrics(m))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = w.Run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, failed := b.snapshot()
		if len(failed) >= 2 {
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

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`risego_queue_jobs_total{queue="okjob",result="done"} 1`,
		`risego_queue_jobs_total{queue="termjob",result="failed"} 1`,
		`risego_queue_jobs_total{queue="retryjob",result="retry"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("指标缺少 %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `queue="termjob",result="retry"`) {
		t.Fatalf("终态失败不应记 retry:\n%s", body)
	}
}
