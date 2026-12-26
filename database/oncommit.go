package database

import (
	"context"
	"log/slog"
	"sync"

	"github.com/baibanser/risego/v2/errs"
)

// OnCommitConfig 有界 OnCommit 回调执行器配置（v1.7.0，ADR-025；v1.7.9 起默认启用）。
// Workers <=0 取默认 2；Queue <=0 取默认 256。未显式配置时 DB 自动安装默认执行器。
type OnCommitConfig struct {
	Workers int
	Queue   int
}

const (
	defaultOnCommitWorkers       = 2
	defaultOnCommitQueue         = 256
	defaultOnCommitOverflowLimit = 64 // V2.0（ADR-083）：默认限制溢出 goroutine 并发，超限内联执行，禁止无界扩张
)

// OnCommitOverflow 队列满时的溢出策略（ADR-050）。
// 零值 OnCommitOverflowGoroutine 为默认行为（降级独立 goroutine，不丢弃、不阻塞提交）；
// OnCommitOverflowSync 在当前提交返回路径内同步降级执行（显式 opt-in，可能阻塞提交返回）。
type OnCommitOverflow int

const (
	OnCommitOverflowGoroutine OnCommitOverflow = iota
	OnCommitOverflowSync
)

// OnCommitFailure 单个 OnCommit 回调失败/panic 的公开安全摘要（ADR-050）。
// Err 为回调返回的错误；Panic 为回调 panic 的恢复值；Overflow 表示该回调由队列满降级执行。
type OnCommitFailure struct {
	Err      error
	Panic    any
	Overflow bool
}

type onCommitExecutor struct {
	workers         int
	size            int
	startOnce       sync.Once
	queue           chan func()
	stop            chan struct{}
	closed          bool
	mu              sync.Mutex
	pending         int
	idle            chan struct{}
	overflow        OnCommitOverflow
	overflowLimit   int // 队列满降级 goroutine 并发上限（<=0 回退默认上限；ADR-083 起不再允许无界）
	overflowRunning int // 当前由队列满降级启动的 goroutine 数（e.mu 保护）
	failureHandler  func(OnCommitFailure)
	logger          *slog.Logger
}

func newOnCommitExecutor(cfg OnCommitConfig) *onCommitExecutor {
	workers := cfg.Workers
	if workers <= 0 {
		workers = defaultOnCommitWorkers
	}
	size := cfg.Queue
	if size <= 0 {
		size = defaultOnCommitQueue
	}
	return &onCommitExecutor{workers: workers, size: size, overflowLimit: defaultOnCommitOverflowLimit}
}

func (e *onCommitExecutor) configure(overflow OnCommitOverflow, handler func(OnCommitFailure), logger *slog.Logger, overflowLimit int) {
	if e == nil {
		return
	}
	if overflowLimit <= 0 {
		overflowLimit = defaultOnCommitOverflowLimit
	}
	e.overflow = overflow
	e.failureHandler = handler
	e.overflowLimit = overflowLimit
	if logger != nil {
		e.logger = logger
	}
}

func (e *onCommitExecutor) ensureStarted() {
	e.startOnce.Do(func() {
		e.queue = make(chan func(), e.size)
		e.stop = make(chan struct{})
		for i := 0; i < e.workers; i++ {
			go e.worker()
		}
	})
}

func (e *onCommitExecutor) worker() {
	for {
		select {
		case task := <-e.queue:
			e.runQueued(task)
		case <-e.stop:
			// 停止后把已入队任务 drain 完再退出，避免已计入 pending 的任务丢失。
			for {
				select {
				case task := <-e.queue:
					e.runQueued(task)
				default:
					return
				}
			}
		}
	}
}

func (e *onCommitExecutor) runQueued(task func()) {
	defer e.finish()
	task()
}

// close 停止 worker 接收新任务；幂等，可安全多次调用。
func (e *onCommitExecutor) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.mu.Unlock()
	e.ensureStarted()
	close(e.stop)
}

func (e *onCommitExecutor) submit(task func(overflow bool)) bool {
	e.ensureStarted()
	run := func() {
		defer e.finish()
		task(true)
	}
	e.mu.Lock()
	if e.closed {
		// DB 已关闭：不再入队/启动 worker，同步执行并走回调失败上报，不静默丢弃。
		e.mu.Unlock()
		task(true)
		return true
	}
	e.pending++
	if e.idle == nil {
		e.idle = make(chan struct{})
	}
	queued := func() { task(false) }
	select {
	case e.queue <- queued:
		e.mu.Unlock()
		return false
	default:
		// 队列满：默认降级为独立 goroutine（不丢弃、不阻塞）；显式 Sync 模式内联执行。
		// 两种方式仍计入 pending 供 WaitOnCommit/Close 等待。
	}
	if e.overflow == OnCommitOverflowSync {
		e.mu.Unlock()
		run()
		return true
	}
	// 溢出 goroutine 并发上限（V2.0/ADR-083 起默认 64，n<=0 回退默认值）：
	// 达到上限时改为当前提交路径内联执行（不丢弃、不新增 goroutine，可能短暂阻塞该提交路径）。
	limit := e.overflowLimit
	if limit <= 0 {
		limit = defaultOnCommitOverflowLimit
	}
	if e.overflowRunning >= limit {
		e.mu.Unlock()
		run()
		return true
	}
	e.overflowRunning++
	e.mu.Unlock()
	go func() {
		defer func() {
			e.mu.Lock()
			e.overflowRunning--
			e.mu.Unlock()
		}()
		run()
	}()
	return true
}

func (e *onCommitExecutor) finish() {
	e.mu.Lock()
	e.pending--
	if e.pending == 0 && e.idle != nil {
		close(e.idle)
		e.idle = nil
	}
	e.mu.Unlock()
}

// wait 等待已入队回调执行完毕或 ctx 结束。
func (e *onCommitExecutor) wait(ctx context.Context) error {
	e.mu.Lock()
	if e.pending == 0 {
		e.mu.Unlock()
		return nil
	}
	ch := e.idle
	e.mu.Unlock()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return errs.Wrap(ctx.Err(), "internal_error", "database: 等待 OnCommit 回调超时/取消")
	}
}

// WithOnCommitConfig 启用有界 OnCommit 回调执行器（v1.7.0，ADR-025）。
// 队列满时降级为独立 goroutine 执行并记录 Warn 日志，不丢弃回调、不阻塞事务提交路径。
// 回调仍是进程内尽力交付（进程崩溃丢失），需要持久化保证的关键副作用请使用 queue.DispatchTx。
func WithOnCommitConfig(cfg OnCommitConfig) DBOption {
	return func(d *DB) {
		d.onCommitExec = newOnCommitExecutor(cfg)
	}
}

// WithOnCommitOverflow 配置队列满溢出策略（ADR-050）；未知取值按默认 goroutine 降级。
func WithOnCommitOverflow(mode OnCommitOverflow) DBOption {
	return func(d *DB) { d.onCommitOverflow = mode }
}

// WithOnCommitOverflowLimit 限制队列满时降级 goroutine 的并发上限（V2.0/ADR-083）。
// 默认上限 64；n > 0 使用显式上限；n <= 0 回退默认上限（不再允许无界扩张）。
// 达到上限时溢出回调改为在当前提交路径内联同步执行（不丢弃、不再新增 goroutine，可能短暂阻塞提交）。
func WithOnCommitOverflowLimit(n int) DBOption {
	return func(d *DB) {
		if n > 0 {
			d.onCommitOverflowLimit = n
		} else {
			d.onCommitOverflowLimit = defaultOnCommitOverflowLimit
		}
	}
}

// WithOnCommitFailureHandler 安装 OnCommit 回调失败/panic 观察器（ADR-050）。
// handler 在回调执行 goroutine 中调用，可能并发调用，MUST 并发安全且快速返回；
// 未安装时仅写日志；handler panic 被隔离记录，不阻断后续回调。
func WithOnCommitFailureHandler(h func(OnCommitFailure)) DBOption {
	return func(d *DB) { d.onCommitFailureHandler = h }
}

// WaitOnCommit 等待已入队 OnCommit 回调排空（ctx 取消/超时返回错误）。
// 未启用有界执行器时立即返回 nil；建议在 App Shutdown 的 StageClose 调用。
func (db *DB) WaitOnCommit(ctx context.Context) error {
	if db == nil || db.onCommitExec == nil {
		return nil
	}
	return db.onCommitExec.wait(ctx)
}
