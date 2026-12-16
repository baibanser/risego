package database

import (
	"context"
	"sync"

	"github.com/baibanser/risego/errs"
)

// OnCommitConfig 有界 OnCommit 回调执行器配置（v1.7.0，ADR-025；v1.7.9 起默认启用）。
// Workers <=0 取默认 2；Queue <=0 取默认 256。未显式配置时 DB 自动安装默认执行器。
type OnCommitConfig struct {
	Workers int
	Queue   int
}

const (
	defaultOnCommitWorkers = 2
	defaultOnCommitQueue   = 256
)

type onCommitExecutor struct {
	workers   int
	size      int
	startOnce sync.Once
	queue     chan func()
	mu        sync.Mutex
	pending   int
	idle      chan struct{}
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
	return &onCommitExecutor{workers: workers, size: size}
}

func (e *onCommitExecutor) ensureStarted() {
	e.startOnce.Do(func() {
		e.queue = make(chan func(), e.size)
		for i := 0; i < e.workers; i++ {
			go func() {
				for task := range e.queue {
					func() {
						defer e.finish()
						task()
					}()
				}
			}()
		}
	})
}

func (e *onCommitExecutor) submit(task func()) bool {
	e.ensureStarted()
	e.mu.Lock()
	e.pending++
	if e.idle == nil {
		e.idle = make(chan struct{})
	}
	e.mu.Unlock()
	select {
	case e.queue <- task:
		return true
	default:
		e.finish()
		return false
	}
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
// 队列满时丢弃回调并记日志，不阻塞事务提交路径（ADR-003）。
func WithOnCommitConfig(cfg OnCommitConfig) DBOption {
	return func(d *DB) {
		d.onCommitExec = newOnCommitExecutor(cfg)
	}
}

// WaitOnCommit 等待已入队 OnCommit 回调排空（ctx 取消/超时返回错误）。
// 未启用有界执行器时立即返回 nil；建议在 App Shutdown 的 StageClose 调用。
func (db *DB) WaitOnCommit(ctx context.Context) error {
	if db == nil || db.onCommitExec == nil {
		return nil
	}
	return db.onCommitExec.wait(ctx)
}
