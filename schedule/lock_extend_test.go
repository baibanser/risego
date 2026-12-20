package schedule_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	"github.com/baibanser/risego/v2/schedule"
)

// fakeLocker 可控的 LockStore + LockExtender：记录续期次数，可注入续期失败。
type fakeLocker struct {
	mu         sync.Mutex
	locks      map[string]string
	extends    atomic.Int64
	failExtend atomic.Bool
}

func newFakeLocker() *fakeLocker { return &fakeLocker{locks: map[string]string{}} }

func (f *fakeLocker) AcquireLock(_ context.Context, key string, _ time.Duration) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, held := f.locks[key]; held {
		return "", false, nil
	}
	token := "tok-" + key
	f.locks[key] = token
	return token, true, nil
}

func (f *fakeLocker) ReleaseLock(_ context.Context, key, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cur, ok := f.locks[key]; ok && cur == token {
		delete(f.locks, key)
	}
	return nil
}

func (f *fakeLocker) ExtendLock(_ context.Context, key, token string, _ time.Duration) (bool, error) {
	f.extends.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failExtend.Load() {
		return false, nil
	}
	if cur, ok := f.locks[key]; ok && cur == token {
		return true, nil
	}
	return false, nil
}

var _ cache.LockStore = (*fakeLocker)(nil)
var _ cache.LockExtender = (*fakeLocker)(nil)

// TestScheduleLockRenewed Q4：长任务持锁期间自动续期（修复前锁 TTL 2 分钟
// 硬编码，任务超时后互斥失效）。
func TestScheduleLockRenewed(t *testing.T) {
	locker := newFakeLocker()
	var runs atomic.Int32
	r := schedule.New().WithTickInterval(10 * time.Millisecond).WithLocker(locker).WithLockTTL(90 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "long", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			runs.Add(1)
			select {
			case <-time.After(300 * time.Millisecond): // 远超 90ms 锁 TTL
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	time.Sleep(400 * time.Millisecond)
	cancel()
	if n := locker.extends.Load(); n < 2 {
		t.Fatalf("长任务期间续期次数=%d, want >= 2", n)
	}
}

// TestScheduleLockLostCancelsTask Q4：续期失败 → 任务被取消（宁可漏跑不可双跑）。
func TestScheduleLockLostCancelsTask(t *testing.T) {
	locker := newFakeLocker()
	locker.failExtend.Store(true)
	var sawCancel atomic.Bool
	r := schedule.New().WithTickInterval(10 * time.Millisecond).WithLocker(locker).WithLockTTL(60 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "guard", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			select {
			case <-time.After(500 * time.Millisecond):
				return nil // 未被取消 → 错
			case <-ctx.Done():
				sawCancel.Store(true)
				return nil
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	time.Sleep(300 * time.Millisecond)
	cancel()
	if !sawCancel.Load() {
		t.Fatal("续期失败应取消任务 ctx")
	}
}

// TestScheduleTaskOutlivesLockTTL Q4 核心回归：任务执行时长超过锁 TTL 时，
// 自动续期保证另一实例无法进入同一任务（修复前 2 分钟后互斥失效）。
func TestScheduleTaskOutlivesLockTTL(t *testing.T) {
	locker := memory.New()
	releaseGate := make(chan struct{})
	var acquired atomic.Bool
	r := schedule.New().WithTickInterval(10 * time.Millisecond).WithLocker(locker).WithLockTTL(80 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "holder", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			time.Sleep(200 * time.Millisecond) // > 80ms TTL
			acquired.Store(true)
			close(releaseGate)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = r.Run(ctx) }()
	// 等任务真正开始持锁
	time.Sleep(50 * time.Millisecond)
	// 在原 TTL（80ms）已过、但任务仍在执行的时点模拟另一实例抢锁
	time.Sleep(60 * time.Millisecond) // 累计 110ms > TTL
	_, ok, err := locker.AcquireLock(context.Background(), cache.MustKey("schedule", "holder"), time.Minute)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	if ok {
		t.Fatal("任务持锁期间（已超原 TTL）另一实例不应获得锁——自动续期失效")
	}
	<-releaseGate
	if !acquired.Load() {
		t.Fatal("任务未正常完成")
	}
	cancel()
}

// TestRunWaitsForRunningTasks Run 停机必须等待在跑任务完成（v1.3.4 修复：
// 此前 ctx.Done 直接 return，goroutine 被遗弃）。
// 任务模拟不理会 ctx 的阻塞工作（如非感知取消的外部调用）。
func TestRunWaitsForRunningTasks(t *testing.T) {
	var finished atomic.Bool
	r := schedule.New().WithTickInterval(10 * time.Millisecond)
	if err := r.Add(schedule.Task{
		Name: "blocking", Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			time.Sleep(200 * time.Millisecond) // 忽略 ctx 的阻塞段
			finished.Store(true)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = r.Run(ctx)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond) // 任务已进入阻塞段
	cancel()
	select {
	case <-done:
		// Run 返回时任务必须已完成
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Run 在在跑任务完成前返回")
	}
	if !finished.Load() {
		t.Fatal("Run 返回但任务尚未完成——停机未等待")
	}
}
