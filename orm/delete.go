package orm

import (
	"context"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"time"
)

// DeleteByIDs 按主键集合批量删除（v1.4.0 B2）：有软删除列 → UPDATE
// deleted_at；否则物理 DELETE。**返回受影响行数**（部分命中不报错，
// ADR-017）；不触发 Hooks。ids 为空 → (0, nil)。
func (r *Repository[T]) DeleteByIDs(ctx context.Context, ids []any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(ids) == 0 {
		return 0, nil
	}
	var in []string
	// 占位符编号：软删除时 deleted_at 占 $1，IN 列表从 $2 起（防冲突——
	// 初版实现 IN 从 $1 起与 deleted_at 撞号，B2 实现期自测发现）
	start := 1
	if r.meta.deleted != "" {
		start = 2
	}
	args := make([]any, 0, len(ids)+1)
	for i, id := range ids {
		in = append(in, r.ph(start+i))
		args = append(args, id)
	}
	var sql string
	if r.meta.deleted != "" {
		args = append([]any{time.Now().UTC()}, args...)
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) +
			" WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ") AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ")"
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Delete 删除：有软删除列 → UPDATE deleted_at（软删除）；否则物理 DELETE。
// 含 Before/AfterDelete 钩子；0 行 → errs.ErrNotFound。
func (r *Repository[T]) Delete(ctx context.Context, id any) error {
	database.CheckGuard(ctx, r.exec)
	var hookTarget *T
	if r.hooks.has(hookBeforeDelete) || r.hooks.has(hookAfterDelete) {
		m, err := r.Find(ctx, id)
		if err != nil {
			return err
		}
		hookTarget = m
		if err := r.hooks.run(ctx, m, hookBeforeDelete); err != nil {
			return err
		}
	}
	var sql string
	if r.meta.deleted != "" {
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(2) + " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1)
	}
	args := []any{time.Now().UTC(), id}
	if r.meta.deleted == "" {
		args = args[1:]
	}
	tag, err := r.exec.Exec(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks.has(hookAfterDelete) && hookTarget != nil {
		return r.hooks.run(ctx, hookTarget, hookAfterDelete)
	}
	return nil
}
