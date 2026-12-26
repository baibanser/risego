package orm

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// Restore 恢复软删除行（文档 04 §5.5，v1.1）：deleted_at 置 NULL，
// 并在模型有时间戳列时同步刷新 updated_at（ADR-100）。
// 仅在模型有软删除列时可用；0 行 → errs.ErrNotFound。
// 含 Before/AfterRestore 钩子。
func (r *Repository[T]) Restore(ctx context.Context, id any) error {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
	if r.meta.deleted == "" {
		return errs.NewError("invalid_argument", "orm: 模型无软删除列，Restore 不可用")
	}
	var hookTarget *T
	if r.hooks.has(hookBeforeRestore) || r.hooks.has(hookAfterRestore) {
		m, err := r.Query(ctx).Unscoped().Where(r.meta.pkCol, id).First(ctx)
		if err != nil {
			return err
		}
		hookTarget = m
		if err := r.hooks.run(ctx, m, hookBeforeRestore); err != nil {
			return err
		}
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + r.qIdent(r.meta.deleted) + " = NULL"
	args := make([]any, 0, 3)
	idPh := 1
	if r.meta.updated != "" {
		args = append(args, time.Now().UTC())
		sql += ", " + r.qIdent(r.meta.updated) + " = " + r.ph(1)
		idPh = 2
	}
	sql += " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(idPh) + " AND " + r.qIdent(r.meta.deleted) + " IS NOT NULL"
	args = append(args, id)
	if r.tenantScoped() {
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(idPh+1)
		args = append(args, tid)
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks.has(hookAfterRestore) && hookTarget != nil {
		return r.hooks.run(ctx, hookTarget, hookAfterRestore)
	}
	return nil
}
