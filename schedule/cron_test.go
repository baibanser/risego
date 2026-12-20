package schedule

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
)

func TestParseCronValid(t *testing.T) {
	cases := []struct {
		expr string
		now  string // RFC3339 UTC
		want string // expected mostRecentSlot RFC3339 UTC; "" means zero
	}{
		{"* * * * *", "2026-12-18T10:23:45Z", "2026-12-18T10:23:00Z"},
		{"*/15 * * * *", "2026-12-18T10:29:00Z", "2026-12-18T10:15:00Z"},
		{"0 2 * * *", "2026-12-18T01:00:00Z", "2026-12-17T02:00:00Z"},
		{"30 9 * * 1-5", "2026-12-18T10:00:00Z", "2026-12-18T09:30:00Z"}, // 周五
		{"0 0 1 1 *", "2026-12-18T10:00:00Z", "2026-01-01T00:00:00Z"},
		{"0 0 * * 7", "2026-12-20T10:00:00Z", "2026-12-20T00:00:00Z"}, // 周日：7 归一化为 0
	}
	for _, tc := range cases {
		spec, err := parseCron(tc.expr)
		if err != nil {
			t.Fatalf("parseCron(%q): %v", tc.expr, err)
		}
		now, _ := time.Parse(time.RFC3339, tc.now)
		got := spec.mostRecentSlot(now, time.UTC)
		want, _ := time.Parse(time.RFC3339, tc.want)
		if !got.Equal(want) {
			t.Fatalf("%q @ %s: got %v, want %v", tc.expr, tc.now, got, want)
		}
	}
}

func TestParseCronInvalid(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *",
		"* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *",
		"5-1 * * * *", "abc * * * *", "1,,2 * * * *",
	} {
		if _, err := parseCron(expr); err == nil {
			t.Fatalf("非法 cron %q 应报错", expr)
		}
	}
}

// Cron 调度：注入空闲时钟，验证到期触发与同槽位不重复。
func TestCronDueWithClockAndRunOnce(t *testing.T) {
	fixed := time.Date(2026, 12, 18, 10, 23, 30, 0, time.UTC)
	var runs atomic.Int32
	r := New().WithTickInterval(2 * time.Millisecond)
	stateOf(r).setNow(func() time.Time { return fixed })
	rec := &captureRecorder{}
	r.WithRecorder(rec)
	if err := r.Cron("cron-task", "*/5 * * * *", func(ctx context.Context) error {
		runs.Add(1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if runs.Load() != 1 {
		t.Fatalf("cron 任务应执行 1 次，实际 %d", runs.Load())
	}
	if err := r.RunOnce(ctx); err != nil { // 新 Runner 同 now → 新实例本地 last 为空，仍会触发
		t.Fatalf("RunOnce 2: %v", err)
	}
	if runs.Load() != 2 {
		t.Fatalf("无持久化去重时第二个 Runner 应执行: %d", runs.Load())
	}
}

// 持久化槽位去重：两个 Runner（模拟重启/多实例）共享 lastRunStore 时同一槽位只执行一次。
func TestLastRunStoreDeduplicatesAcrossRunners(t *testing.T) {
	fixed := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	store := memory.New()
	var runs atomic.Int32
	newRunner := func() *Runner {
		r := New().WithTickInterval(2 * time.Millisecond).WithLastRunStore(store)
		stateOf(r).setNow(func() time.Time { return fixed })
		if err := r.Add(Task{Name: "dedupe", Interval: time.Hour, Fn: func(ctx context.Context) error {
			runs.Add(1)
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := newRunner().RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := newRunner().RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("同槽位应仅执行 1 次，实际 %d", runs.Load())
	}
	// 下一个周期槽位（+1h）应再次执行
	fixed = fixed.Add(time.Hour)
	if err := newRunner().RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 2 {
		t.Fatalf("新槽位应执行，实际 %d", runs.Load())
	}
}

func TestCronValidation(t *testing.T) {
	fn := func(context.Context) error { return nil }
	r := New()
	if err := r.Cron("b", "bad", fn); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 cron 应 invalid: %v", err)
	}
	if err := r.Cron("c", "*/5 * * * *", fn); err != nil {
		t.Fatalf("合法 cron 注册失败: %v", err)
	}
	if err := r.Cron("c", "* * * * *", fn); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("重名 cron 任务应 invalid: %v", err)
	}
	if err := r.Cron("", "* * * * *", fn); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空名应 invalid: %v", err)
	}
}

// 槽位键稳定性：DailyAt/Cron/Interval 的 slot 在同一周期内不变。
func TestSlotSeqStable(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 5, 0, time.UTC)
	r := New()
	if err := r.Cron("c", "0 * * * *", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.slotSeq(Task{Name: "unknown", Loc: time.UTC}, now); ok {
		t.Fatal("未知 cron 任务应 ok=false")
	}
	q1, _ := r.slotSeq(Task{Name: "d", At: "10:00", Loc: time.UTC}, now)
	q2, _ := r.slotSeq(Task{Name: "d", At: "10:00", Loc: time.UTC}, now.Add(time.Hour))
	if q1 != q2 {
		t.Fatal("同一天 DailyAt 槽位应稳定")
	}
	q1, _ = r.slotSeq(Task{Name: "d", At: "10:00", Loc: time.UTC}, now.Add(24*time.Hour))
	if q2 == q1 {
		t.Fatal("次日 DailyAt 槽位应变化")
	}
	c1, ok1 := r.slotSeq(Task{Name: "c", Loc: time.UTC}, now)
	c2, ok2 := r.slotSeq(Task{Name: "c", Loc: time.UTC}, now.Add(30*time.Second))
	if !ok1 || !ok2 || c1 != c2 {
		t.Fatal("同一 cron 槽位内应稳定")
	}
	if c1 == 0 {
		t.Fatal("cron 槽位应为正 Unix 秒")
	}
	c3, _ := r.slotSeq(Task{Name: "c", Loc: time.UTC}, now.Add(time.Hour))
	if c3 == c1 {
		t.Fatal("下一 cron 槽位应变化")
	}
	i1, _ := r.slotSeq(Task{Name: "i", Interval: time.Hour}, now)
	i2, _ := r.slotSeq(Task{Name: "i", Interval: time.Hour}, now.Add(10*time.Second))
	i3, _ := r.slotSeq(Task{Name: "i", Interval: time.Hour}, now.Add(time.Hour))
	if i1 != i2 || i1 == i3 {
		t.Fatal("Interval 时间桶槽位应稳定且逐桶递增")
	}
}
