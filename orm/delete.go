package orm

import (
	"context"
	"errors"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// DeleteByIDs 按主键集合批量删除（v1.4.0 B2）：有软删除列 → UPDATE
// deleted_at；否则物理 DELETE。**返回受影响行数**（部分命中不报错，
// ADR-017）；ids 为空 → (0, nil)。
// v1.7.15 起若注册 BeforeDelete/AfterDelete：仅对存在的行（软删过滤后）
// 逐条触发钩子并逐行删除（不再单条批量 SQL）；部分写入失败返回已生效行数与错误。
func (r *Repository[T]) DeleteByIDs(ctx context.Context, ids []any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(ids) == 0 {
		return 0, nil
	}
	if r.hooks.has(hookBeforeDelete) || r.hooks.has(hookAfterDelete) {
		var affected int64
		for _, id := range ids {
			m, err := r.Find(ctx, id)
			if errors.Is(err, errs.ErrNotFound) {
				continue
			}
			if err != nil {
				return affected, err
			}
			if r.hooks.has(hookBeforeDelete) {
				if err := r.hooks.run(ctx, m, hookBeforeDelete); err != nil {
					return affected, err
				}
			}
			n, err := r.deleteByIDRows(ctx, id)
			if err != nil {
				return affected, err
			}
			if n == 0 {
				continue
			}
			affected += n
			if r.hooks.has(hookAfterDelete) {
				if err := r.hooks.run(ctx, m, hookAfterDelete); err != nil {
					return affected, err
				}
			}
		}
		return affected, nil
	}
	return r.deleteByIDsRaw(ctx, ids)
}

func (r *Repository[T]) deleteByIDsRaw(ctx context.Context, ids []any) (int64, error) {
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
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// deleteByIDRows 执行单行删除（软删或物理），返回受影响行数。
func (r *Repository[T]) deleteByIDRows(ctx context.Context, id any) (int64, error) {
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
	tag, err := r.execSQL(ctx, sql, args...)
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
	n, err := r.deleteByIDRows(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return errs.ErrNotFound
	}
	if r.hooks.has(hookAfterDelete) && hookTarget != nil {
		return r.hooks.run(ctx, hookTarget, hookAfterDelete)
	}
	return nil
}
