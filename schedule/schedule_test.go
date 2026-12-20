package schedule_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schedule"
)

type rec struct {
	mu      sync.Mutex
	records []schedule.RunRecord
}

func (r *rec) Record(ctx context.Context, x schedule.RunRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, x)
}

func (r *rec) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.records)
}

func (r *rec) skippedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, x := range r.records {
		if x.Skipped {
			n++
		}
	}
	return n
}

func TestDueLogic(t *testing.T) {
	r := schedule.New().WithTickInterval(20 * time.Millisecond)
	// 直接经内部 due 判定不可达（包外），通过 Run 行为验证
	// 此处验证注册校验
	if err := r.Add(schedule.Task{Name: "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("缺 Fn/Interval 应报错")
	}
	if err := r.Add(schedule.Task{Name: "x", Fn: func(ctx context.Context) error { return nil }, At: "25:00"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("非法 At 应报错")
	}
}

func TestIntervalTaskRuns(t *testing.T) {
	r := schedule.New().WithTickInterval(20 * time.Millisecond)
	rec := &rec{}
	r.WithRecorder(rec)
	runs := make(chan struct{}, 4)
	if err := r.Add(schedule.Task{
		Name:     "fast",
		Fn:       func(ctx context.Context) error { runs <- struct{}{}; return nil },
		Interval: 100 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	time.Sleep(400 * time.Millisecond)
	cancel()
	if len(runs) < 2 {
		t.Fatalf("周期任务应运行 ≥2 次，实际 %d", len(runs))
	}
	if rec.count() < 2 {
		t.Fatalf("应产生执行记录: %d", len(rec.records))
	}
}

func TestDailyAtValidationAndTimezone(t *testing.T) {
	r := schedule.New().WithTickInterval(20 * time.Millisecond)
	if err := r.DailyAt("nightly", "02:00", func(ctx context.Context) error { return nil },
		schedule.WithTimezone(nil)); err != nil {
		t.Fatal(err)
	}
	// 未到时刻不得触发（启动后 1.2s 内验证）
	ran := make(chan struct{}, 1)
	if err := r.DailyAt("far", "23:59", func(ctx context.Context) error {
		ran <- struct{}{}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	time.Sleep(1200 * time.Millisecond)
	cancel()
	if len(ran) != 0 {
		t.Fatal("未到时刻不得运行")
	}
}

// 多实例互斥：同任务名并发触发，锁被占用的实例记 Skipped。
func TestLockMutualExclusion(t *testing.T) {
	locker := memory.New()
	r := schedule.New().WithTickInterval(20 * time.Millisecond)
	r.WithLocker(locker)
	if err := r.Add(schedule.Task{
		Name:     "contested",
		Fn:       func(ctx context.Context) error { return nil },
		Interval: 50 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	// 直接占用锁模拟其他实例持有
	key := cache.MustKey("schedule", "contested")
	release, err := cache.Lock(context.Background(), locker, key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	rec := &rec{}
	r.WithRecorder(rec)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	time.Sleep(300 * time.Millisecond)
	cancel()
	release()
	if rec.skippedCount() == 0 {
		t.Fatal("锁被其他实例持有时应记 Skipped（多实例互斥）")
	}
}

// v1.7.0（ADR-025）：Runner 参数校验、重名任务拒绝与重复 Run 保护。
func TestRunValidationAndReentry(t *testing.T) {
	if err := schedule.New().WithTickInterval(0).Run(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 tick 应 invalid_argument: %v", err)
	}
	if err := schedule.New().WithLocker(memory.New()).WithLockTTL(0).Run(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("配置 locker 时非法 lockTTL 应 invalid_argument: %v", err)
	}
	r := schedule.New()
	fn := func(context.Context) error { return nil }
	if err := r.Add(schedule.Task{Name: "dup", Fn: fn, Interval: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(schedule.Task{Name: "dup", Fn: fn, Interval: time.Hour}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("重名任务应 invalid_argument: %v", err)
	}
	running := schedule.New().WithTickInterval(5 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- running.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	if err := running.Run(context.Background()); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 Run 应 conflict: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("首个 Run 应正常退出: %v", err)
	}
}

// v1.7.4 P-06：任务 panic 被恢复为 recorded error，不崩溃进程。
func TestTaskPanicRecovered(t *testing.T) {
	r := schedule.New().WithTickInterval(10 * time.Millisecond)
	rec := &rec{}
	r.WithRecorder(rec)
	ran := make(chan struct{}, 1)
	if err := r.Add(schedule.Task{
		Name:     "panic-task",
		Interval: 50 * time.Millisecond,
		Fn: func(ctx context.Context) error {
			select {
			case ran <- struct{}{}:
			default:
			}
			panic("boom")
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Fatal("panic 任务未运行")
	}
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 应正常返回: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run 未退出")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	found := false
	for _, x := range rec.records {
		if x.Err != nil && errors.Is(x.Err, errs.ErrInternal) {
			found = true
		}
	}
	if !found {
		t.Fatalf("panic 应记录为 internal_error 执行错误: %+v", rec.records)
	}
}

// v1.7.4 P-06：同任务执行时间超过 Interval 时同实例不并发重入（本轮跳过）。
func TestTaskDoesNotOverlapInSameInstance(t *testing.T) {
	r := schedule.New().WithTickInterval(10 * time.Millisecond)
	rec := &rec{}
	r.WithRecorder(rec)
	var active, maxActive int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	if err := r.Add(schedule.Task{
		Name:     "long-task",
		Interval: 20 * time.Millisecond,
		Fn: func(ctx context.Context) error {
			cur := atomic.AddInt32(&active, 1)
			for {
				old := atomic.LoadInt32(&maxActive)
				if cur <= old || atomic.CompareAndSwapInt32(&maxActive, old, cur) {
					break
				}
			}
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			atomic.AddInt32(&active, -1)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("长任务未启动")
	}
	time.Sleep(80 * time.Millisecond) // 多个 Interval 过去
	close(release)
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 返回错误: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run 未退出")
	}
	if got := atomic.LoadInt32(&maxActive); got != 1 {
		t.Fatalf("同实例同任务不得并发重入: maxActive=%d", got)
	}
	if rec.skippedCount() == 0 {
		t.Fatal("执行中长期任务应在后续 tick 被跳过并记录 Skipped")
	}
}
