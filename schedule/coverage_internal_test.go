package schedule

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

// 默认 slogRecorder 的 skipped/error/done 分支（覆盖率回归补齐）。
func TestSlogRecorderBranches(t *testing.T) {
	rec := slogRecorder{l: slog.New(slog.NewTextHandler(io.Discard, nil))}
	now := time.Now().UTC()
	rec.Record(context.Background(), RunRecord{Task: "t", StartedAt: now, Skipped: true})
	rec.Record(context.Background(), RunRecord{Task: "t", StartedAt: now, Err: errors.New("boom")})
	rec.Record(context.Background(), RunRecord{Task: "t", StartedAt: now, Duration: time.Millisecond})
}

// Add 校验分支与 EveryMinute 注册（确定性覆盖，不依赖时钟）。
func TestAddValidationAndEveryMinute(t *testing.T) {
	fn := func(context.Context) error { return nil }
	r := New()
	if err := r.Add(Task{Name: "no-schedule", Fn: fn}); err == nil {
		t.Fatal("缺少 Interval 与 At 应报错")
	}
	if err := r.Add(Task{Name: "bad-at", Fn: fn, At: "bad"}); err == nil {
		t.Fatal("非法 At 格式应报错")
	}
	if err := r.EveryMinute("minute", fn); err != nil {
		t.Fatalf("EveryMinute 注册失败: %v", err)
	}
	if len(r.snapshot()) != 1 || r.snapshot()[0].Interval != time.Minute {
		t.Fatalf("EveryMinute 应注册 1 分钟周期任务: %+v", r.snapshot())
	}
}

// 每日任务 due 分支：未到点、已过点首次补跑、当天已跑、隔天已跑，以及非法 At。
func TestDueDailyAtBranches(t *testing.T) {
	loc := time.UTC
	runner := New()
	task := Task{Name: "daily", At: "12:00", Loc: loc}
	last := map[string]time.Time{}

	before := time.Date(2026, 12, 17, 11, 0, 0, 0, loc)
	if runner.due(task, last, before) {
		t.Fatal("未到点不应运行")
	}
	after := time.Date(2026, 12, 17, 13, 0, 0, 0, loc)
	if !runner.due(task, last, after) {
		t.Fatal("今天已过点且未跑应补运行一次")
	}
	last[task.Name] = time.Date(2026, 12, 17, 13, 5, 0, 0, loc)
	if runner.due(task, last, time.Date(2026, 12, 17, 14, 0, 0, 0, loc)) {
		t.Fatal("当天已跑不应重复运行")
	}
	last[task.Name] = time.Date(2026, 12, 16, 13, 0, 0, 0, loc)
	if !runner.due(task, last, after) {
		t.Fatal("上次运行早于今天应到点运行")
	}
	bad := Task{Name: "bad", At: "bad", Loc: loc}
	if runner.due(bad, last, after) {
		t.Fatal("非法 At 不应运行")
	}
}

type errLocker struct{}

func (errLocker) AcquireLock(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, errors.New("lock backend down")
}

func (errLocker) ReleaseLock(context.Context, string, string) error { return nil }

type captureRecorder struct {
	records []RunRecord
}

func (c *captureRecorder) Record(_ context.Context, r RunRecord) {
	c.records = append(c.records, r)
}

// 锁获取错误：记录任务错误并跳过执行（不崩溃、不误跑）。
func TestRunTaskLockAcquireErrorRecords(t *testing.T) {
	rec := &captureRecorder{}
	r := New().WithRecorder(rec).WithLocker(errLocker{})
	ran := false
	r.runTask(context.Background(), Task{
		Name: "lock-error",
		Fn: func(context.Context) error {
			ran = true
			return nil
		},
	}, time.Now())
	if ran {
		t.Fatal("锁获取失败时不应执行任务")
	}
	if len(rec.records) != 1 || rec.records[0].Err == nil {
		t.Fatalf("应记录 1 条带错误的执行记录: %+v", rec.records)
	}
}
