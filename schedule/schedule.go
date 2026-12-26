// Package schedule 是任务调度器（总纲 §9.3）：
// 单实例由 schedule:run 常驻；多实例经 LockStore 互斥（同一时刻单执行者，
// 持锁期间自动续期，Q4）；执行记录经 Recorder 落库（rise_schedule_runs）；
// 错过执行默认补一次。
package schedule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/errs"
)

// Task 一个调度任务。
type Task struct {
	Name     string
	Fn       func(ctx context.Context) error
	Interval time.Duration // 周期任务
	At       string        // "02:00" 每日任务
	Loc      *time.Location
}

// runnerState 附加状态（cron 注册表、槽位去重存储、测试时钟），
// 直接挂载于 Runner 未导出状态字段（R-11/ADR-043）。
type runnerState struct {
	mu      sync.Mutex
	cron    map[string]*cronSpec
	lastRun cache.Store
	now     func() time.Time

	slotMu sync.Mutex
	slots  map[string]cronSlotCache // P-11：任务名 → 最近/下一槽位窗口缓存
}

// cronSlotCache 缓存某任务在某时区下的最近槽位窗口 [slot, next)：now 落在窗口内直接命中，
// 避免每个 tick 重复多年逐日/逐分钟扫描（due 与 slotSeq 共享同一结果）。
type cronSlotCache struct {
	spec *cronSpec
	loc  *time.Location
	slot time.Time
	next time.Time
}

func (st *runnerState) getCron(name string) *cronSpec {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.cron[name]
}
func (st *runnerState) setCron(name string, spec *cronSpec) {
	st.mu.Lock()
	st.cron[name] = spec
	st.mu.Unlock()
}
func (st *runnerState) getLastRun() cache.Store {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.lastRun
}
func (st *runnerState) setLastRun(store cache.Store) {
	st.mu.Lock()
	st.lastRun = store
	st.mu.Unlock()
}
func (st *runnerState) getNow() func() time.Time {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.now
}
func (st *runnerState) setNow(fn func() time.Time) {
	st.mu.Lock()
	st.now = fn
	st.mu.Unlock()
}

// stateOf 返回 Runner 附加状态（首次访问惰性初始化，随 Runner 生命周期回收）。
func stateOf(r *Runner) *runnerState {
	r.stateOnce.Do(func() {
		if r.state == nil {
			r.state = &runnerState{cron: map[string]*cronSpec{}}
		}
	})
	return r.state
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
	mu              sync.Mutex
	tasks           []Task
	locker          cache.LockStore // 可选：多实例互斥
	lockTTL         time.Duration   // 锁 TTL（Q4：持锁期间自动续期，长任务不再受 TTL 上限约束）
	recorder        Recorder
	tick            time.Duration
	shutdownTimeout *time.Duration // 停机排空宽限期（nil=默认 30s）

	runMu   sync.Mutex
	running bool

	taskMu       sync.Mutex
	runningTasks map[string]bool // 同实例内任务执行中标记（防长任务重入，v1.7.4 P-06）

	stateOnce sync.Once
	state     *runnerState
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

// WithShutdownTimeout 设置优雅停机时等待在跑任务完成的宽限期（默认 30s，与 queue.Worker 对齐）。
// 停机后停止新调度并在宽限期内等待在跑任务完成，超时则取消任务 ctx 并等待其退出；
// d <= 0 时 Run/RunOnce 启动校验返回 invalid_argument。
func (r *Runner) WithShutdownTimeout(d time.Duration) *Runner { r.shutdownTimeout = &d; return r }

const defaultShutdownTimeout = 30 * time.Second

func (r *Runner) shutdownTimeoutValue() time.Duration {
	if r.shutdownTimeout == nil {
		return defaultShutdownTimeout
	}
	return *r.shutdownTimeout
}

// WithLastRunStore 按计划槽位持久化去重（v1.7.15）：取得互斥锁后记录/检查
// 「任务+计划槽位」键，使重启或其它实例在互斥锁释放后不会重复执行同一槽位。
// 复用 cache.Store（memory / Redis / cache/database 驱动均可）。
func (r *Runner) WithLastRunStore(store cache.Store) *Runner { stateOf(r).setLastRun(store); return r }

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

// WithTimezone DailyAt/Cron 时区选项。
func WithTimezone(loc *time.Location) func(*Task) {
	return func(t *Task) { t.Loc = loc }
}

// Cron 注册 5 字段 cron 任务（分 时 日 月 周；支持 * , - /；日/周均不以 * 开头时取 OR，
// 任一字段以 * 开头（含 */n）时取 AND 且字段解析限制仍生效）。
func (r *Runner) Cron(name, expr string, fn func(ctx context.Context) error, opts ...func(*Task)) error {
	if name == "" || fn == nil {
		return errs.NewError("invalid_argument", "schedule: 任务需要 Name 与 Fn")
	}
	spec, err := parseCron(expr)
	if err != nil {
		return err
	}
	t := Task{Name: name, Fn: fn}
	for _, f := range opts {
		f(&t)
	}
	if t.Loc == nil {
		t.Loc = time.UTC
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.tasks {
		if existing.Name == t.Name {
			return errs.NewError("invalid_argument", fmt.Sprintf("schedule: 任务名 %q 重复", t.Name))
		}
	}
	r.tasks = append(r.tasks, t)
	stateOf(r).setCron(t.Name, spec)
	return nil
}

// Run 常驻循环：ctx 取消后停止新调度，等待在跑任务在停机宽限期内完成再退出
// （超时才取消任务 ctx 并等待其退出；默认 30s，WithShutdownTimeout 可配）。
// 错过执行：每次 tick 检查「上次应运行时间」，缺多次只补一次（默认补偿）。
func (r *Runner) Run(ctx context.Context) error { return r.run(ctx, false) }

// RunOnce 执行一轮 tick 调度（触发到期任务并等待本轮任务完成）后返回。
func (r *Runner) RunOnce(ctx context.Context) error { return r.run(ctx, true) }

// waitTasks 等待在跑任务完成；超过停机宽限期则取消任务 ctx。
// 取消后再做一次有界的硬等待（同等于 shutdownTimeout），若任务仍不响应取消则
// 返回 timeout 错误而非永久阻塞调用方（COR-02，ADR-103）。此时未退出任务的
// goroutine 仍在后台运行，调用方需自行兜底资源清理。
func (r *Runner) waitTasks(wg *sync.WaitGroup, cancel context.CancelFunc) error {
	timeout := r.shutdownTimeoutValue()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		slog.Warn("schedule: 停机等待在跑任务超时，取消在跑任务", "timeout", timeout)
		cancel()
	}
	hard := time.NewTimer(timeout)
	defer hard.Stop()
	select {
	case <-done:
		return nil
	case <-hard.C:
		slog.Error("schedule: 取消后任务仍未在硬宽限内退出", "grace", timeout)
		return errs.NewError("timeout",
			"schedule: 停机宽限期与取消宽限均超时，仍有任务未响应取消；其 goroutine 仍在后台运行")
	}
}

func (r *Runner) run(ctx context.Context, once bool) error {
	if r.tick <= 0 {
		return errs.NewError("invalid_argument", "schedule: tick interval 必须 > 0")
	}
	if r.locker != nil && r.lockTTL <= 0 {
		return errs.NewError("invalid_argument", "schedule: lock TTL 必须 > 0")
	}
	if r.shutdownTimeoutValue() <= 0 {
		return errs.NewError("invalid_argument", "schedule: shutdown timeout 必须 > 0")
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
	// Run 常驻循环的任务执行 ctx 与停机信号解耦：保留 ctx 值，停机时先等待排空，
	// 超时才取消；RunOnce 为显式单次执行，任务 ctx 直接继承调用方取消（COR-03）。
	taskBase := context.WithoutCancel(ctx)
	if once {
		taskBase = ctx
	}
	taskCtxAll, cancelTasks := context.WithCancel(taskBase)
	defer cancelTasks()
	last := map[string]time.Time{}
	var wg sync.WaitGroup
	if once {
		// RunOnce 立即以当前时刻执行一轮调度，不等待首个 ticker 周期；
		// 已取消的 ctx 保持既有契约：不执行任务直接返回 nil。
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		r.dispatch(taskCtxAll, &wg, last, r.currentTime(time.Now()))
		return r.waitTasks(&wg, cancelTasks)
	}
	ticker := time.NewTicker(r.tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return r.waitTasks(&wg, cancelTasks) // 优雅排空：等待在跑任务（宽限期内）
		case now := <-ticker.C:
			r.dispatch(taskCtxAll, &wg, last, r.currentTime(now))
		}
	}
}

// dispatch 对一个 tick 时刻判定并并发触发所有到期任务。
func (r *Runner) dispatch(ctx context.Context, wg *sync.WaitGroup, last map[string]time.Time, now time.Time) {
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

// currentTime 优先使用注入时钟（测试确定性），否则使用 ticker 时间。
func (r *Runner) currentTime(tick time.Time) time.Time {
	if fn := stateOf(r).getNow(); fn != nil {
		return fn()
	}
	return tick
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
	if t.Interval <= 0 && t.At == "" {
		spec := stateOf(r).getCron(t.Name)
		if spec == nil {
			return false
		}
		slot := r.cronSlot(t.Name, spec, t.Loc, now)
		if slot.IsZero() {
			return false
		}
		if !ran {
			return true // 启动晚于最近槽位 → 补一次
		}
		return prev.Before(slot)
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
		key := cache.MustKey("schedule", taskKeyPart(t.Name))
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
				interval := r.lockTTL / 3
				if interval <= 0 {
					interval = time.Millisecond
				}
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for {
					select {
					case <-stop:
						return
					case <-ticker.C:
						extCtx, extCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
						ok, err := ext.ExtendLock(extCtx, key, token, r.lockTTL)
						extCancel()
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
	lastRun := stateOf(r).getLastRun()
	var seq int64
	var hasSlot bool
	var cursorKey string
	if lastRun != nil {
		seq, hasSlot = r.slotSeq(t, now)
		if hasSlot {
			cursorKey = cache.MustKey("schedule", "last", taskKeyPart(t.Name))
			if v, gerr := cache.Get[int64](ctx, lastRun, cursorKey); gerr == nil {
				if v >= seq {
					r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Skipped: true})
					return
				}
			} else if !errors.Is(gerr, errs.ErrMiss) {
				r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Err: gerr})
				return
			}
		}
	}
	err := callTask(taskCtx, t.Fn)
	if err == nil && lastRun != nil && hasSlot {
		if serr := cache.Set(ctx, lastRun, cursorKey, seq, lastRunTTL(t)); serr != nil {
			slog.Warn("schedule: 写入槽位游标失败", "task", t.Name, "error", serr)
		}
	}
	r.recorder.Record(ctx, RunRecord{Task: t.Name, StartedAt: started, Duration: time.Since(started), Err: err})
}

// taskKeyPart 将任务名转换为缓存键合法段：合法名保持原样（滚动升级兼容），
// 含非法字符（冒号/空格/中文等）的名字按 SHA-256 截断 hex 编码，避免 MustKey panic。
func taskKeyPart(name string) string {
	if _, err := cache.Key("schedule", name); err == nil {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return "x" + hex.EncodeToString(sum[:16])
}

// cronSlot 返回任务在 now 的最近计划槽位（P-11 带窗口缓存：命中条件 slot <= now < next）。
func (r *Runner) cronSlot(name string, spec *cronSpec, loc *time.Location, now time.Time) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	st := stateOf(r)
	st.slotMu.Lock()
	if e, ok := st.slots[name]; ok && e.spec == spec && e.loc == loc &&
		!now.Before(e.slot) && (e.next.IsZero() || now.Before(e.next)) {
		slot := e.slot
		st.slotMu.Unlock()
		return slot
	}
	st.slotMu.Unlock()
	// 锁外扫描，避免长时间持锁阻塞其他任务缓存访问。
	slot := spec.mostRecentSlot(now, loc)
	var next time.Time
	if !slot.IsZero() {
		next = spec.nextSlotAfter(slot, loc)
	}
	st.slotMu.Lock()
	if st.slots == nil {
		st.slots = map[string]cronSlotCache{}
	}
	st.slots[name] = cronSlotCache{spec: spec, loc: loc, slot: slot, next: next}
	st.slotMu.Unlock()
	return slot
}

// slotSeq 生成本次计划槽位序号（单调递增）：Interval 时间桶序号、Daily 本地日期序号、
// Cron 最近槽位 Unix 秒。返回 ok=false 表示当前无到期槽位（Cron 无匹配/未注册）。
func (r *Runner) slotSeq(t Task, now time.Time) (int64, bool) {
	switch {
	case t.Interval > 0:
		return now.UTC().UnixNano() / int64(t.Interval), true
	case t.At != "":
		loc := t.Loc
		if loc == nil {
			loc = time.UTC
		}
		ly, lm, ld := now.In(loc).Date()
		return int64(ly)*10000 + int64(lm)*100 + int64(ld), true
	default:
		if spec := stateOf(r).getCron(t.Name); spec != nil {
			slot := r.cronSlot(t.Name, spec, t.Loc, now)
			if !slot.IsZero() {
				return slot.Unix(), true
			}
		}
		return 0, false
	}
}

// lastRunTTL 游标键保留时长：Interval 至少 48h 或不短于 2 个周期；Daily 48h；
// Cron 400 天（每次任务仅一个游标键，覆盖多年周期/闰年回看）。
func lastRunTTL(t Task) time.Duration {
	ttl := 48 * time.Hour
	if t.Interval > 0 && t.Interval*2 > ttl {
		ttl = t.Interval * 2
	}
	if t.Interval <= 0 && t.At == "" {
		ttl = 400 * 24 * time.Hour
	}
	return ttl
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
