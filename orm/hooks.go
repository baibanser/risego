package orm

import (
	"context"
	"sync"
)

// Hooks 模型事件（文档 04 §5.5）：显式注册，不靠方法名反射；
// 任一钩子返回 error 即中止并向上返回。TP 对照：before_insert 等（迁移表登记）。
// v1.7.0（ADR-025）：注册与执行通过内部 RWMutex 同步；执行前取快照后无锁调用，
// 允许回调内再注册且不阻塞。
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
	*dst = append(*dst, fn)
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

func (h *Hooks[T]) snapshot(kind hookKind) []func(context.Context, *T) error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var src []func(context.Context, *T) error
	switch kind {
	case hookBeforeCreate:
		src = h.beforeCreate
	case hookAfterCreate:
		src = h.afterCreate
	case hookBeforeUpdate:
		src = h.beforeUpdate
	case hookAfterUpdate:
		src = h.afterUpdate
	case hookBeforeDelete:
		src = h.beforeDelete
	case hookAfterDelete:
		src = h.afterDelete
	case hookBeforeRestore:
		src = h.beforeRestore
	case hookAfterRestore:
		src = h.afterRestore
	}
	if len(src) == 0 {
		return nil
	}
	return append([]func(context.Context, *T) error(nil), src...)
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
	return len(h.snapshot(kind)) > 0
}
