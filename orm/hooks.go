package orm

import (
	"context"
	"sync"
)

// Hooks 模型事件（文档 04 §5.5）：显式注册，不靠方法名反射；
// 任一钩子返回 error 即中止并向上返回。TP 对照：before_insert 等（迁移表登记）。
// v1.7.0（ADR-025）：注册与执行通过内部 RWMutex 同步；注册采用 copy-on-write
// 发布新切片，读取路径取已发布只读快照（无逐次复制分配），允许回调内再注册且不阻塞、
// 不进入当前执行快照。
//
// 失败语义（文档 04 §5.1 / ADR-037，v1.x 冻结）：
//   - Before*：在 SQL 执行前运行；返回 error 中止操作并原样返回，后续钩子不执行。
//   - After*：在 SQL 执行后运行；返回 error 原样返回给调用方，不会自动回滚
//     已执行的写入。非事务调用下数据已持久化，MUST NOT 当作“未写入”直接重试；
//     需要原子回滚时 MUST 在 database.DB.Transaction 内调用并透传错误。
//   - 同一类钩子中首个返回 error 的钩子中止后续同类钩子；钩子 panic 不隔离，向上传播。
//   - 触发矩阵（ADR-039）：Create / Save / Delete / Restore 触发；CreateAll 逐项触发
//     Before/AfterCreate；UpdateByID / UpdateByIDs 仅对存在行逐行触发 Before/AfterUpdate；
//     DeleteByIDs 仅对存在行逐行触发 Before/AfterDelete；Builder.Upsert 与 Builder
//     批量 Update/Delete 不触发。
type Hooks[T any] struct {
	mu            sync.RWMutex
	beforeCreate  []func(context.Context, *T) error
	afterCreate   []func(context.Context, *T) error
	beforeUpdate  []func(context.Context, *T) error
	afterUpdate   []func(context.Context, *T) error
	beforeDelete  []func(context.Context, *T) error
	afterDelete   []func(context.Context, *T) error
	beforeRestore []func(context.Context, *T) error
	afterRestore  []func(context.Context, *T) error
}

func (h *Hooks[T]) appendLocked(dst *[]func(context.Context, *T) error, fn func(context.Context, *T) error) {
	h.mu.Lock()
	// copy-on-write：发布全新切片，旧切片只读共享，读路径无需复制。
	next := make([]func(context.Context, *T) error, len(*dst)+1)
	copy(next, *dst)
	next[len(*dst)] = fn
	*dst = next
	h.mu.Unlock()
}

func (h *Hooks[T]) BeforeCreate(fn func(context.Context, *T) error) {
	h.appendLocked(&h.beforeCreate, fn)
}
func (h *Hooks[T]) AfterCreate(fn func(context.Context, *T) error) {
	h.appendLocked(&h.afterCreate, fn)
}
func (h *Hooks[T]) BeforeUpdate(fn func(context.Context, *T) error) {
	h.appendLocked(&h.beforeUpdate, fn)
}
func (h *Hooks[T]) AfterUpdate(fn func(context.Context, *T) error) {
	h.appendLocked(&h.afterUpdate, fn)
}
func (h *Hooks[T]) BeforeDelete(fn func(context.Context, *T) error) {
	h.appendLocked(&h.beforeDelete, fn)
}
func (h *Hooks[T]) AfterDelete(fn func(context.Context, *T) error) {
	h.appendLocked(&h.afterDelete, fn)
}
func (h *Hooks[T]) BeforeRestore(fn func(context.Context, *T) error) {
	h.appendLocked(&h.beforeRestore, fn)
}
func (h *Hooks[T]) AfterRestore(fn func(context.Context, *T) error) {
	h.appendLocked(&h.afterRestore, fn)
}

type hookKind int

const (
	hookBeforeCreate hookKind = iota
	hookAfterCreate
	hookBeforeUpdate
	hookAfterUpdate
	hookBeforeDelete
	hookAfterDelete
	hookBeforeRestore
	hookAfterRestore
)

// hookSliceLocked 调用方须持有 h.mu（读或写锁）。
func (h *Hooks[T]) hookSliceLocked(kind hookKind) []func(context.Context, *T) error {
	switch kind {
	case hookBeforeCreate:
		return h.beforeCreate
	case hookAfterCreate:
		return h.afterCreate
	case hookBeforeUpdate:
		return h.beforeUpdate
	case hookAfterUpdate:
		return h.afterUpdate
	case hookBeforeDelete:
		return h.beforeDelete
	case hookAfterDelete:
		return h.afterDelete
	case hookBeforeRestore:
		return h.beforeRestore
	case hookAfterRestore:
		return h.afterRestore
	}
	return nil
}

// snapshot 返回已发布的只读钩子切片快照（copy-on-write 语义，调用方不得修改）。
func (h *Hooks[T]) snapshot(kind hookKind) []func(context.Context, *T) error {
	h.mu.RLock()
	src := h.hookSliceLocked(kind)
	h.mu.RUnlock()
	return src
}

func (h *Hooks[T]) run(ctx context.Context, m *T, kind hookKind) error {
	for _, fn := range h.snapshot(kind) {
		if err := fn(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// has 判断某类钩子是否已注册（用于 Delete/Restore 避免无钩子时额外查询）。
func (h *Hooks[T]) has(kind hookKind) bool {
	h.mu.RLock()
	n := len(h.hookSliceLocked(kind))
	h.mu.RUnlock()
	return n > 0
}
