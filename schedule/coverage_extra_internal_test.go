package schedule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/errs"
)

func TestParseCronErrorBranches(t *testing.T) {
	for _, expr := range []string{
		"x * * * *", "* x * * *", "* * x * *", "* * * x *", "* * * * x",
		"1,,2 * * * *", "*/x * * * *", "1-2-3 * * * *", "5-2 * * * *", "60 * * * *",
	} {
		if _, err := parseCron(expr); err == nil || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法表达式 %q 应 invalid: %v", expr, err)
		}
	}
}

func TestCronDayMatchingSemantics(t *testing.T) {
	loc := time.UTC
	// 日与周同时受限 → OR：2026-12-18 为周五（5），但日=18 也匹配
	spec, err := parseCron("0 12 18 * 1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, loc)
	if got := spec.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, loc)) {
		t.Fatalf("日/周 OR 语义不符: %v", got)
	}
	// 仅周受限
	spec2, _ := parseCron("0 12 * * 1")
	if got := spec2.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 14, 12, 0, 0, 0, loc)) {
		t.Fatalf("仅周受限应匹配周一: %v", got)
	}
	// 仅日受限
	spec3, _ := parseCron("0 12 18 * *")
	if got := spec3.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, loc)) {
		t.Fatalf("仅日受限应匹配 18 日: %v", got)
	}
}

func TestRunnerStateAndRunOnceCanceled(t *testing.T) {
	r := New()
	st1 := stateOf(r)
	st2 := stateOf(r)
	if st1 != st2 {
		t.Fatal("stateOf 应返回同一状态")
	}
	// Cron 空 Fn / 空名
	if err := r.Cron("x", "* * * * *", nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("nil Fn 应 invalid")
	}
	if err := r.Cron("", "* * * * *", func(context.Context) error { return nil }); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("空名应 invalid")
	}
	// RunOnce：ctx 已取消走 ctx.Done 分支
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r2 := New().WithTickInterval(time.Millisecond)
	if err := r2.RunOnce(ctx); err != nil {
		t.Fatalf("取消的 RunOnce 应返回 nil: %v", err)
	}
	// slotID 默认分支与 lastRunTTL 长周期
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if got := r.slotID(Task{Name: "unknown", Loc: time.UTC}, now); got[:1] != "x" {
		t.Fatalf("未知 cron 任务应返回 x 前缀: %q", got)
	}
	if ttl := lastRunTTL(Task{Interval: 100 * time.Hour}); ttl != 200*time.Hour {
		t.Fatalf("长周期 TTL 应取 2 倍周期: %v", ttl)
	}
}

// fakeLastRunStore 可注入 Get/Set 错误与已有槽位。
type fakeLastRunStore struct {
	getVal []byte
	getErr error
	setErr error
}

func (f *fakeLastRunStore) Get(context.Context, string) ([]byte, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.getVal != nil {
		return f.getVal, nil
	}
	return nil, errs.ErrMiss
}
func (f *fakeLastRunStore) Set(context.Context, string, []byte, time.Duration) error {
	return f.setErr
}
func (f *fakeLastRunStore) Delete(context.Context, string) error         { return nil }
func (f *fakeLastRunStore) Exists(context.Context, string) (bool, error) { return false, nil }
func (f *fakeLastRunStore) Incr(context.Context, string, int64) (int64, error) {
	return 0, nil
}
func (f *fakeLastRunStore) Expire(context.Context, string, time.Duration) (bool, error) {
	return false, nil
}

var _ cache.Store = (*fakeLastRunStore)(nil)

func TestRunTaskLastRunStoreBranches(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	task := Task{Name: "task-x", Interval: time.Hour, Fn: func(context.Context) error { return nil }}

	// Get 返回非 Miss 错误 → 记录错误且不执行
	rec := &captureRecorder{}
	r := New().WithRecorder(rec).WithLastRunStore(&fakeLastRunStore{getErr: errors.New("store down")})
	r.runTask(context.Background(), task, now)
	if len(rec.records) != 1 || rec.records[0].Err == nil {
		t.Fatalf("Get 错误应记录: %+v", rec.records)
	}
	// Set 错误 → 记录错误且不执行
	rec2 := &captureRecorder{}
	r2 := New().WithRecorder(rec2).WithLastRunStore(&fakeLastRunStore{setErr: errors.New("write down")})
	r2.runTask(context.Background(), task, now)
	if len(rec2.records) != 1 || rec2.records[0].Err == nil {
		t.Fatalf("Set 错误应记录: %+v", rec2.records)
	}
	// 已有槽位 → Skipped
	rec3 := &captureRecorder{}
	r3 := New().WithRecorder(rec3).WithLastRunStore(&fakeLastRunStore{getVal: []byte("true")})
	r3.runTask(context.Background(), task, now)
	if len(rec3.records) != 1 || !rec3.records[0].Skipped {
		t.Fatalf("已有槽位应 Skipped: %+v", rec3.records)
	}
}
