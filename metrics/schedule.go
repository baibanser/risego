// Package metrics 适配器：框架组件指标接线（总纲 §11.2）。
package metrics

import (
	"context"

	"github.com/baibanser/risego/v2/schedule"
)

// ScheduleRecorder 调度执行记录 → risego_schedule_runs_total。
// 可叠加在既有 Recorder 之上（记录与指标同时生效）。
func ScheduleRecorder(m *Metrics, next schedule.Recorder) schedule.Recorder {
	return &scheduleRecorder{m: m, next: next}
}

type scheduleRecorder struct {
	m    *Metrics
	next schedule.Recorder
}

func (s *scheduleRecorder) Record(ctx context.Context, r schedule.RunRecord) {
	result := "ok"
	if r.Skipped {
		result = "skipped"
	} else if r.Err != nil {
		result = "failed"
	}
	s.m.IncScheduleRun(r.Task, result)
	if s.next != nil {
		s.next.Record(ctx, r)
	}
}
