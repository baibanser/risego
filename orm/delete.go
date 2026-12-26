package orm

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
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
	ids = r.dedupeIDs(ids)
	if r.hooks.has(hookBeforeDelete) || r.hooks.has(hookAfterDelete) {
		models, err := r.prefetchByIDs(ctx, ids)
		if err != nil {
			return 0, err
		}
		var affected int64
		for _, id := range ids {
			m, ok := models[r.idLookupKey(id)]
			if !ok {
				continue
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
	if len(ids) == 0 {
		return 0, nil
	}
	soft := r.meta.deleted != ""
	extra := 0
	if soft {
		extra++
	}
	if r.tenantScoped() {
		extra++
	}
	chunk := batchIDChunkSize(0, extra)
	now := time.Now().UTC()
	var affected int64
	for start := 0; start < len(ids); start += chunk {
		end := min(start+chunk, len(ids))
		batch := ids[start:end]
		args := make([]any, 0, extra+len(batch))
		phBase := 0
		var sqlStr string
		if soft {
			args = append(args, now)
			phBase = 1
			sets := r.qIdent(r.meta.deleted) + " = " + r.ph(1)
			if r.meta.updated != "" {
				sets += ", " + r.qIdent(r.meta.updated) + " = " + r.ph(1)
			}
			sqlStr = "UPDATE " + r.qIdent(r.meta.table) + " SET " + sets +
				" WHERE " + r.qIdent(r.meta.pkCol) + " IN ("
		} else {
			sqlStr = "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " IN ("
		}
		in := make([]string, 0, len(batch))
		for i, id := range batch {
			in = append(in, r.ph(phBase+1+i))
			args = append(args, id)
		}
		sqlStr += joinCols(in) + ")"
		if soft {
			sqlStr += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
		}
		if r.tenantScoped() {
			sqlStr += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(phBase+len(batch)+1)
			args = append(args, tid)
		}
		tag, err := r.execSQL(ctx, sqlStr, args...)
		if err != nil {
			return affected, wrapDB(err)
		}
		affected += tag.RowsAffected()
	}
	return affected, nil
}

// deleteByIDRows 执行单行删除（软删或物理），返回受影响行数。
func (r *Repository[T]) deleteByIDRows(ctx context.Context, id any, tid string) (int64, error) {
	args := make([]any, 0, 3)
	var sql string
	if r.meta.deleted != "" {
		args = append(args, time.Now().UTC())
		sets := r.qIdent(r.meta.deleted) + " = " + r.ph(1)
		if r.meta.updated != "" {
			sets += ", " + r.qIdent(r.meta.updated) + " = " + r.ph(1)
		}
		sql = "UPDATE " + r.qIdent(r.meta.table) + " SET " + sets + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(2) + " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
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

// ForceDelete 按主键物理删除（即使模型启用软删除也执行 DELETE，不附加 deleted_at 过滤），
// 可清理已软删行；遵守租户 fail-closed 并触发 BeforeDelete/AfterDelete 钩子；0 行返回
// errs.ErrNotFound。不改变 Delete 对软删除模型的默认软删行为（ADR-077）。
func (r *Repository[T]) ForceDelete(ctx context.Context, id any) error {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
	var hookTarget *T
	if r.hooks.has(hookBeforeDelete) || r.hooks.has(hookAfterDelete) {
		m, err := r.Query(ctx).Unscoped().Where(r.meta.pkCol, id).First(ctx)
		if err != nil {
			return err
		}
		hookTarget = m
		if err := r.hooks.run(ctx, m, hookBeforeDelete); err != nil {
			return err
		}
	}
	sql := "DELETE FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1)
	args := []any{id}
	if r.tenantScoped() {
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(2)
		args = append(args, tid)
	}
	tag, err := r.execSQL(ctx, sql, args...)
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
