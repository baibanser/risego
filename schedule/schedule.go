// Package schedule 是任务调度器（总纲 §9.3）：
// 单实例由 schedule:run 常驻；多实例经 LockStore 互斥（同一时刻单执行者，
// 持锁期间自动续期，Q4）；执行记录经 Recorder 落库（rise_schedule_runs）；
// 错过执行默认补一次。
package schedule

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/errs"
)

// Task 一个调度任务。
type Task struct {
	Name     string
	Fn       func(ctx context.Context) error
	Interval time.Duration // 周期任务
	At       string        // "02:00" 每日任务
	Loc      *time.Location
}

// Recorder 执行记录接口（MUST 记录开始/结束/结果/耗时，总纲 §9.3）。
// 数据库实现可在项目内经 database.DB 落 rise_schedule_runs 表。
type Recorder interface {
	Record(ctx context.Context, r RunRecord)
}

// RunRecord 一次执行记录。
type RunRecord struct {
	Task      string
	StartedAt time.Time
	Duration  time.Duration
	Err       error // nil = 成功
	Skipped   bool  // 锁被其他实例持有
}

type slogRecorder struct{ l *slog.Logger }

func (s slogRecorder) Record(ctx context.Context, r RunRecord) {
	l := s.l.With("task", r.Task, "started_at", r.StartedAt, "duration_ms", r.Duration.Milliseconds())
	if r.Skipped {
		l.Info("task skipped (lock held)")
		return
	}
	if r.Err != nil {
		l.Error("task failed", "error", r.Err.Error())
		return
	}
	l.Info("task done")
}

// Runner 调度器。
type Runner struct {
	mu       sync.Mutex
	tasks    []Task
	locker   cache.LockStore // 可选：多实例互斥
	lockTTL  time.Duration   // 锁 TTL（Q4：持锁期间自动续期，长任务不再受 TTL 上限约束）
	recorder Recorder
	tick     time.Duration

	runMu   sync.Mutex
	running bool

	taskMu       sync.Mutex
	runningTasks map[string]bool // 同实例内任务执行中标记（防长任务重入，v1.7.4 P-06）
}

// New 构造调度器。
func New() *Runner {
	return &Runner{recorder: slogRecorder{l: slog.Default()}, tick: time.Second, lockTTL: 2 * time.Minute}
}

// WithTickInterval 检查周期（默认 1s；测试/低延迟场景可调小）。
func (r *Runner) WithTickInterval(d time.Duration) *Runner { r.tick = d; return r }

// WithLocker 多实例互斥（传实现 cache.LockStore 的驱动，如 Redis）。
func (r *Runner) WithLocker(l cache.LockStore) *Runner { r.locker = l; return r }

// WithLockTTL 锁 TTL（默认 2m，Q4）：锁到期前每 TTL/3 自动续期，
// TTL 只需覆盖续期节奏，任务执行时长不受其约束。
func (r *Runner) WithLockTTL(d time.Duration) *Runner { r.lockTTL = d; return r }

// WithRecorder 执行记录（默认 slog）。
func (r *Runner) WithRecorder(rec Recorder) *Runner { r.recorder = rec; return r }

// Add 注册任务（Name/Fn/Interval 或 At）。
func (r *Runner) Add(t Task) error {
	if t.Name == "" || t.Fn == nil {
		return errs.NewError("invalid_argument", "schedule: 任务需要 Name 与 Fn")
	}
	if t.Interval <= 0 && t.At == "" {
		return errs.NewError("invalid_argument", "schedule: 任务需要 Interval 或 At")
	}
	if t.At != "" {
		parts := strings.Split(t.At, ":")
		if len(parts) != 2 {
			return errs.NewError("invalid_argument", "schedule: At 格式必须为 HH:MM")
		}
		// 范围校验在注册期暴露
		if _, _, err := parseAt(t.At); err != nil {
			return err
		}
	}
	if t.Loc == nil {
		t.Loc = time.UTC // 默认 UTC（D19；DailyAt 显式声明时区由调用方传入）
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.tasks {
		if existing.Name == t.Name {
			return errs.NewError("invalid_argument", fmt.Sprintf("schedule: 任务名 %q 重复", t.Name))
		}
	}
	r.tasks = append(r.tasks, t)
	return nil
}

// EveryMinute 注册每分钟任务。
func (r *Runner) EveryMinute(name string, fn func(ctx context.Context) error) error {
	return r.Add(Task{Name: name, Fn: fn, Interval: time.Minute})
}

// DailyAt 注册每日 HH:MM 任务（时区显式，默认 UTC）。
func (r *Runner) DailyAt(name, at string, fn func(ctx context.Context) error, opts ...func(*Task)) error {
	t := Task{Name: name, Fn: fn, At: at}
	for _, f := range opts {
		f(&t)
	}
	return r.Add(t)
}

// WithTimezone DailyAt 时区选项。
func WithTimezone(loc *time.Location) func(*Task) {
	return func(t *Task) { t.Loc = loc }
}

// Run 常驻循环：ctx 取消后等待在跑任务完成再退出（v1.3.4 兑现注释承诺，
// 此前 ctx.Done 直接 return，不等待 goroutine）。
// 错过执行：每次 tick 检查「上次应运行时间」，缺多次只补一次（默认补偿）。
func (r *Runner) Run(ctx context.Context) error {
	if r.tick <= 0 {
		return errs.NewError("invalid_argument", "schedule: tick interval 必须 > 0")
	}
	if r.locker != nil && r.lockTTL <= 0 {
		return errs.NewError("invalid_argument", "schedule: lock TTL 必须 > 0")
	}
	r.runMu.Lock()
	if r.running {
		r.runMu.Unlock()
		return errs.NewError("conflict", "schedule: Runner 已在运行，不能重复启动")
	}
	r.running = true
	r.runMu.Unlock()
	defer func() {
		r.runMu.Lock()
		r.running = false
		r.runMu.Unlock()
	}()
	last := map[string]time.Time{}
	ticker := time.NewTicker(r.tick)
	defer ticker.Stop()
	var wg sync.WaitGroup
	for {
		select {
		case <-ctx.Done():
			wg.Wait() // Q4 的锁续期/释放随任务完成自然收尾后再退出
			return nil
		case now := <-ticker.C:
			for _, t := range r.snapshot() {
				if !r.due(t, last, now) {
					continue
				}
				last[t.Name] = now
				wg.Add(1)
				go func(t Task, now time.Time) {
					defer wg.Done()
					r.runTask(ctx, t, now) // 并发运行不同任务；单任务由互斥保证
				}(t, now)
			}
		}
	}
}

func (r *Runner) snapshot() []Task {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Task(nil), r.tasks...)
}

// due 判定任务到期；缺多次只补一次。
func (r *Runner) due(t Task, last map[string]time.Time, now time.Time) bool {
	prev, ran := last[t.Name]
	if t.Interval > 0 {
		if !ran {
			return true // 周期任务首次立即执行
		}
		return now.Sub(prev) >= t.Interval
	}
	// 每日任务：本地时区到达 At 时刻且今天未跑（启动晚于时刻 → 补一次）
	hh, mm, err := parseAt(t.At)
	if err != nil {
		return false
	}
	local := now.In(t.Loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), hh, mm, 0, 0, t.Loc)
	if local.Before(today) {
		return false // 尚未到点：首次也不运行
	}
	if !ran {
		return true // 今天已过点且未跑 → 补一次
	}
	return prev.Before(today)
}

func parseAt(s string) (int, int, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0, errs.NewError("invalid_argument", "schedule: At 格式必须为 HH:MM")
	}
	hh, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, errs.NewError("invalid_argument", "schedule: At 小时必须为数字")
	}
	mm, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, errs.NewError("invalid_argument", "schedule: At 分钟必须为数字")
	}
	if hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, errs.NewError("invalid_argument", "schedule: At 超出范围")
	}
	return hh, mm, nil
}

// runTask 单任务执行：可选锁互斥（持锁自动续期）+ 记录。
// v1.7.4 P-06：Fn panic 被恢复并记录为任务错误（不再带崩进程）；
// 同实例同任务上一轮仍在运行时跳过本轮，防止执行时间超过 Interval 时并发重入。
func (r *Runner) runTask(ctx context.Context, t Task, now time.Time) {
	started := time.Now().UTC()
	if !r.beginTask(t.Name) {
		r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Skipped: true})
		return
	}
	defer r.endTask(t.Name)
	taskCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if r.locker != nil {
		key := cache.MustKey("schedule", t.Name)
		token, ok, err := r.locker.AcquireLock(ctx, key, r.lockTTL)
		if err != nil {
			r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Err: err})
			return
		}
		if !ok {
			r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Skipped: true})
			return
		}
		// Q4：持锁期间每 lockTTL/3 自动续期；续期失败 → 取消任务并记 Err
		// （宁可漏跑不可双跑：锁丢失后其他实例可能已进入同一任务）。
		defer func() { _ = r.locker.ReleaseLock(context.WithoutCancel(ctx), key, token) }()
		if ext, canExtend := r.locker.(cache.LockExtender); canExtend {
			stop := make(chan struct{})
			go func() {
				ticker := time.NewTicker(r.lockTTL / 3)
				defer ticker.Stop()
				for {
					select {
					case <-stop:
						return
					case <-ticker.C:
						ok, err := ext.ExtendLock(ctx, key, token, r.lockTTL)
						if err != nil || !ok {
							slog.Warn("schedule: 锁续期失败，取消任务", "task", t.Name, "error", err)
							cancel()
							return
						}
					}
				}
			}()
			defer close(stop)
		}
	}
	err := callTask(taskCtx, t.Fn)
	r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Duration: time.Since(started), Err: err})
}

func (r *Runner) beginTask(name string) bool {
	r.taskMu.Lock()
	defer r.taskMu.Unlock()
	if r.runningTasks == nil {
		r.runningTasks = map[string]bool{}
	}
	if r.runningTasks[name] {
		return false
	}
	r.runningTasks[name] = true
	return true
}

func (r *Runner) endTask(name string) {
	r.taskMu.Lock()
	delete(r.runningTasks, name)
	r.taskMu.Unlock()
}

// callTask 执行任务并恢复 panic 为 *errs.Error（错误统一约定）。
func callTask(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errs.NewError("internal_error", fmt.Sprintf("schedule: 任务 panic: %v", p))
		}
	}()
	return fn(ctx)
}
