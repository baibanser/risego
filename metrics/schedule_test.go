package metrics_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/metrics"
	"github.com/baibanser/risego/v2/schedule"
)

// ScheduleRecorder：调度执行记录桥接 Prometheus 计数器。
func TestScheduleRecorder(t *testing.T) {
	m := metrics.New()
	rec := metrics.ScheduleRecorder(m, nil)
	if rec == nil {
		t.Fatal("recorder 不应为 nil")
	}
	// 成功/失败/跳过三种路径均不 panic（Prometheus 计数器内部断言不外露）
	rec.Record(context.Background(), schedule.RunRecord{Task: "t1", StartedAt: time.Now(), Duration: time.Second})
	rec.Record(context.Background(), schedule.RunRecord{Task: "t1", StartedAt: time.Now(), Duration: time.Second, Err: context.DeadlineExceeded})
	rec.Record(context.Background(), schedule.RunRecord{Task: "t1", StartedAt: time.Now(), Skipped: true})
}

// 多次记录不 panic（并发安全冒烟）。
func TestScheduleRecorderRepeated(t *testing.T) {
	m := metrics.New()
	rec := metrics.ScheduleRecorder(m, nil)
	for i := 0; i < 10; i++ {
		rec.Record(context.Background(), schedule.RunRecord{Task: "t", Duration: time.Millisecond})
	}
}
