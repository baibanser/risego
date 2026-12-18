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
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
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
			n, err := r.deleteByIDRows(ctx, id, tid)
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
	return r.deleteByIDsRaw(ctx, ids, tid)
}

func (r *Repository[T]) deleteByIDsRaw(ctx context.Context, ids []any, tid string) (int64, error) {
	args := make([]any, 0, len(ids)+2)
	var sql string
	if r.meta.deleted != "" {
		args = append(args, time.Now().UTC())
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) +
			" WHERE " + r.qIdent(r.meta.pkCol) + " IN ("
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " IN ("
	}
	in := make([]string, 0, len(ids))
	for _, id := range ids {
		in = append(in, r.ph(len(args)+1))
		args = append(args, id)
	}
	sql += joinCols(in) + ")"
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	if r.tenantScoped() {
		args = append(args, tid)
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(len(args))
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// deleteByIDRows 执行单行删除（软删或物理），返回受影响行数。
func (r *Repository[T]) deleteByIDRows(ctx context.Context, id any, tid string) (int64, error) {
	args := make([]any, 0, 3)
	var sql string
	if r.meta.deleted != "" {
		args = append(args, time.Now().UTC())
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = " + r.ph(1) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(2) + " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
		args = append(args, id)
	} else {
		sql = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1)
		args = append(args, id)
	}
	if r.tenantScoped() {
		args = append(args, tid)
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(len(args))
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
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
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
	n, err := r.deleteByIDRows(ctx, id, tid)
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
