// Package event 是进程内事件总线（总纲 §9.4）：
// 同步监听器按注册顺序执行；任一返回 error 时后续不再执行并向上返回
// （ContinueOnError 可放宽）；事务后派发按 ADR-003 显式传 tx。
package event

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"sync"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// Bus 事件总线。
type Bus struct {
	mu              sync.RWMutex
	handlers        map[reflect.Type][]handlerEntry
	continueOnError bool
	logger          *slog.Logger
	errorHandler    func(ctx context.Context, event any, err error)
}

type handlerEntry struct {
	fn func(ctx context.Context, e any) error
}

// Option 总线选项。
type Option func(*Bus)

// ContinueOnError 某监听器失败后继续执行其余监听器（默认中断并返回错误）。
func ContinueOnError() Option { return func(b *Bus) { b.continueOnError = true } }

// WithLogger 日志（事务后派发回调失败时使用）。
func WithLogger(l *slog.Logger) Option { return func(b *Bus) { b.logger = l } }

// WithErrorHandler 观测事务后异步派发监听器失败/panic（ADR-050）。
// handler 在派发 goroutine 中调用，可能并发调用，MUST 并发安全且快速返回；
// handler panic 被隔离记录；同步 Dispatch 仍返回错误，行为不变。
func WithErrorHandler(h func(ctx context.Context, event any, err error)) Option {
	return func(b *Bus) { b.errorHandler = h }
}

// NewBus 构造事件总线。
func NewBus(opts ...Option) *Bus {
	b := &Bus{handlers: map[reflect.Type][]handlerEntry{}, logger: slog.Default()}
	for _, f := range opts {
		f(b)
	}
	return b
}

// Subscribe 注册类型化监听器（D12 风格：泛型函数接收具体事件类型）。
func Subscribe[T any](b *Bus, fn func(ctx context.Context, e T) error) {
	t := reflect.TypeOf(*new(T))
	entry := handlerEntry{
		fn: func(ctx context.Context, e any) error {
			te, ok := e.(T)
			if !ok {
				return nil
			}
			return fn(ctx, te)
		},
	}
	b.mu.Lock()
	// copy-on-write：发布新切片，已发布快照只读，派发路径无需逐次复制。
	cur := b.handlers[t]
	next := make([]handlerEntry, len(cur)+1)
	copy(next, cur)
	next[len(cur)] = entry
	b.handlers[t] = next
	b.mu.Unlock()
}

// Dispatch 同步派发：按注册顺序执行；默认任一失败即中断并返回该错误。
// 监听器 panic → 转为错误（失败矩阵 #8：panic 恢复边界）。
func (b *Bus) Dispatch(ctx context.Context, e any) error {
	t := reflect.TypeOf(e)
	b.mu.RLock()
	entries := b.handlers[t] // 只读快照（copy-on-write 发布，后续注册不修改旧切片）
	b.mu.RUnlock()
	for _, h := range entries {
		if err := safeCall(h.fn, ctx, e); err != nil {
			if b.continueOnError {
				b.logger.Warn("事件监听器失败（ContinueOnError）",
					"event", t.String(), "delivery", "in-process", "msg", err.Error())
				continue
			}
			return err
		}
	}
	return nil
}

func safeCall(fn func(ctx context.Context, e any) error, ctx context.Context, e any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errs.Wrap(fmt.Errorf("listener panic: %v", r), "internal_error", "事件监听器 panic")
		}
	}()
	return fn(ctx, e)
}

// DispatchAfterCommit 事务后派发（ADR-003 显式传 tx）：
// tx 提交成功后派发；回滚则不派发。
// 回调在提交路径外异步执行，失败仅记日志（ADR-003 已定语义）。
// 仅适用于进程内非关键副作用（进程崩溃会丢失）；需要持久化保证的关键事件 MUST
// 使用 queue.DispatchTx 与业务写同事务落库（见 docs/queue-contract.md）。
// listener panic 经 safeCall 转为错误记录，不阻断同批后续 listener。
func DispatchAfterCommit[T any](ctx context.Context, tx *database.Tx, b *Bus, e T) error {
	eAny := any(e)
	t := reflect.TypeOf(e)
	tx.OnCommit(func() {
		fireCtx := context.WithoutCancel(ctx)
		b.mu.RLock()
		entries := b.handlers[t] // 只读快照（copy-on-write 发布）
		b.mu.RUnlock()
		for _, h := range entries {
			if err := safeCall(h.fn, fireCtx, eAny); err != nil {
				b.logger.Error("事务后事件监听器失败",
					"event", t.String(), "delivery", "in-process", "msg", err.Error())
				b.notifyErrorHandler(fireCtx, eAny, err)
			}
		}
	})
	return nil
}

func (b *Bus) notifyErrorHandler(ctx context.Context, ev any, err error) {
	if b == nil || b.errorHandler == nil {
		return
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				b.logger.Error("事务后事件错误观察器 panic", "delivery", "in-process", "panic", r)
			}
		}()
		b.errorHandler(ctx, ev, err)
	}()
}
