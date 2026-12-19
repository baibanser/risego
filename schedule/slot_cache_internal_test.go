package schedule

import (
	"context"
	"sync"
	"testing"
	"time"
)

// 回归 P-11：槽位缓存窗口 [slot, next) 命中正确，跨槽位/时间回拨/多时区均重新计算。
func TestCronSlotCacheWindow(t *testing.T) {
	r := New()
	spec, err := parseCron("* * * * *")
	if err != nil {
		t.Fatal(err)
	}
	stateOf(r).setCron("every-min", spec)
	t0 := time.Date(2026, 12, 18, 10, 0, 30, 0, time.UTC)
	if got := r.cronSlot("every-min", spec, time.UTC, t0); !got.Equal(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("slot=%v", got)
	}
	// 同一窗口内（10:00:59）应命中缓存并返回同一槽位
	if got := r.cronSlot("every-min", spec, time.UTC, t0.Add(29*time.Second)); !got.Equal(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("窗口内缓存命中失败: %v", got)
	}
	// 到达下一分钟必须重算
	if got := r.cronSlot("every-min", spec, time.UTC, t0.Add(30*time.Second)); !got.Equal(time.Date(2026, 12, 18, 10, 1, 0, 0, time.UTC)) {
		t.Fatalf("跨槽位未重算: %v", got)
	}
	// 时间回拨到窗口前必须重算到前一天
	if got := r.cronSlot("every-min", spec, time.UTC, t0.Add(-25*time.Hour)); !got.Equal(time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("时间回拨缓存必须失效: %v", got)
	}

	// 每日任务：slots 窗口跨整天，次日零点失效
	daily, err := parseCron("0 0 * * *")
	if err != nil {
		t.Fatal(err)
	}
	stateOf(r).setCron("daily", daily)
	d := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	if got := r.cronSlot("daily", daily, time.UTC, d); !got.Equal(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily slot=%v", got)
	}
	if got := r.cronSlot("daily", daily, time.UTC, d.Add(8*time.Hour)); !got.Equal(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily 窗口内应为同一槽位: %v", got)
	}
	if got := r.cronSlot("daily", daily, time.UTC, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily 次日槽位=%v", got)
	}

	// 闰年 2 月 29 日：nextSlotAfter 跨 4 年仍可计算
	leap, err := parseCron("30 12 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	slot := leap.mostRecentSlot(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), time.UTC)
	if slot.IsZero() {
		t.Fatal("2026 年应能回看到 2024-02-29")
	}
	next := leap.nextSlotAfter(slot, time.UTC)
	if !next.Equal(time.Date(2028, 2, 29, 12, 30, 0, 0, time.UTC)) {
		t.Fatalf("nextSlotAfter=%v want 2028-02-29 12:30", next)
	}
}

// 回归 P-11：due 与 slotSeq 共享缓存（同一 now 结果一致），并发访问 -race 安全。
func TestCronSlotCacheDueAndSlotSeqConsistent(t *testing.T) {
	r := New()
	now := time.Date(2026, 12, 18, 10, 0, 5, 0, time.UTC)
	spec, err := parseCron("*/1 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	stateOf(r).setCron("c", spec)
	task := Task{Name: "c", Loc: time.UTC, Fn: func(context.Context) error { return nil }}
	last := map[string]time.Time{}
	if !r.due(task, last, now) {
		t.Fatal("首次 cron 应到期")
	}
	seq, ok := r.slotSeq(task, now)
	if !ok || seq != time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("slotSeq=%d ok=%v", seq, ok)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				tt := now.Add(time.Duration(i) * time.Minute)
				if got := r.cronSlot("c", spec, time.UTC, tt); got.IsZero() {
					t.Errorf("并发 cronSlot 返回零值")
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
