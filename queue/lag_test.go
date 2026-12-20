package queue_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/queue"
)

type lagBackend struct{}

func (lagBackend) Ensure(context.Context) error                     { return nil }
func (lagBackend) Enqueue(context.Context, queue.EnqueueSpec) error { return nil }
func (lagBackend) Claim(context.Context, time.Duration) (*queue.Claimed, error) {
	return nil, nil
}
func (lagBackend) Complete(context.Context, string) error                            { return nil }
func (lagBackend) Fail(context.Context, queue.Claimed, int, time.Time, string) error { return nil }
func (lagBackend) RequeueExpired(context.Context) (int64, error)                     { return 0, nil }
func (lagBackend) Failed(context.Context, int) ([]queue.FailedJob, error)            { return nil, nil }
func (lagBackend) RetryFailed(context.Context, []string) (int64, error)              { return 0, nil }
func (lagBackend) Lag(context.Context) (float64, error)                              { return 3.5, nil }

// v1.7.7 阶段2：Worker.WithLagMetrics 在 Run 期间周期采集 Backend.Lag 并随 ctx 停止。
func TestWorkerLagMetricsCollection(t *testing.T) {
	m := metrics.New()
	w := queue.NewWorker(lagBackend{}, queue.HandlerRegistry{},
		queue.WithMetrics(m),
		queue.WithPollInterval(5*time.Millisecond),
		queue.WithLagMetrics("default", 2*time.Millisecond),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if err := w.Run(ctx); err != nil {
		t.Fatalf("Worker.Run: %v", err)
	}
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, mf := range mfs {
		if mf.GetName() != metrics.MetricQueueLag {
			continue
		}
		for _, met := range mf.GetMetric() {
			for _, lp := range met.GetLabel() {
				if lp.GetName() == "queue" && lp.GetValue() == "default" && met.GetGauge().GetValue() == 3.5 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("未采集到 risego_queue_lag_seconds{queue=default}=3.5")
	}
}
