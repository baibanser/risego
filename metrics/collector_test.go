package metrics_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/metrics"
)

// v1.7.5：可选周期采集器按配置采集 DB 连接池与队列 Lag；错误队列跳过不 panic。
func TestCollectorCollectsDBPoolAndQueueLag(t *testing.T) {
	m := metrics.New()
	c := metrics.NewCollector(m, metrics.CollectorConfig{
		Interval: 5 * time.Millisecond,
		DBStats:  func() (int, int, int) { return 2, 3, 4 },
		QueueLag: map[string]func(context.Context) (float64, error){
			"default": func(context.Context) (float64, error) { return 7.5, nil },
			"broken":  func(context.Context) (float64, error) { return 0, errors.New("boom") },
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	deadline := time.Now().Add(time.Second)
	var gotPool, gotLag bool
	for time.Now().Before(deadline) {
		mfs, err := m.Registry().Gather()
		if err != nil {
			t.Fatal(err)
		}
		gotPool, gotLag = false, false
		for _, mf := range mfs {
			switch mf.GetName() {
			case metrics.MetricDBPoolConns:
				for _, mt := range mf.GetMetric() {
					labels := map[string]string{}
					for _, lp := range mt.GetLabel() {
						labels[lp.GetName()] = lp.GetValue()
					}
					switch labels["state"] {
					case "used":
						gotPool = gotPool || mt.GetGauge().GetValue() == 2
					case "idle":
						gotPool = gotPool || mt.GetGauge().GetValue() == 3
					case "max":
						gotPool = gotPool || mt.GetGauge().GetValue() == 4
					}
				}
			case metrics.MetricQueueLag:
				for _, mt := range mf.GetMetric() {
					for _, lp := range mt.GetLabel() {
						if lp.GetName() == "queue" && lp.GetValue() == "default" && mt.GetGauge().GetValue() == 7.5 {
							gotLag = true
						}
					}
				}
			}
		}
		if gotPool && gotLag {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Collector.Run 未随 ctx 退出")
	}
	if !gotPool || !gotLag {
		t.Fatalf("采集器未写入指标: pool=%v lag=%v", gotPool, gotLag)
	}
}
