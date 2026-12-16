package orm

import (
	"context"
	"reflect"
	"sort"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// Save 主键为零值 → 插入（Create 全语义含钩子）；否则全字段更新
// + updated_at 自动维护（文档 04 §5.3，语义必须在使用文档写明）。
// 更新 0 行视为资源不存在 → errs.ErrNotFound。
func (r *Repository[T]) Save(ctx context.Context, m *T) error {
	pkField := fieldByIndex(deref(reflect.ValueOf(m)), r.meta.pkIndex)
	var pkZero bool
	if r.meta.uuidPK {
		pkZero = pkField.String() == ""
	} else {
		pkZero = pkField.Int() == 0
	}
	if pkZero {
		return r.Create(ctx, m)
	}
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return err
		}
	}
	rv := deref(reflect.ValueOf(m))
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, time.Now().UTC())
	}
	cols, args := r.meta.insertValues(rv)
	// 修复（v1.2.0，真实 PG 环境暴露的 M4 潜伏缺陷）：updated_at 由下方
	// 统一分支赋值；created_at 不随 Save 更新——从 SET 列排除，避免重复赋值。
	filtered := make([]string, 0, len(cols))
	fargs := make([]any, 0, len(args))
	for i, c := range cols {
		if c == r.meta.updated || c == r.meta.created {
			continue
		}
		filtered = append(filtered, c)
		fargs = append(fargs, args[i])
	}
	cols, args = filtered, fargs
	sets := make([]string, 0, len(cols)+1)
	for i, c := range cols {
		sets = append(sets, r.qIdent(c)+" = "+r.ph(i+1))
	}
	argN := len(cols)
	if r.meta.updated != "" {
		argN++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(argN))
		args = append(args, time.Now().UTC())
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(argN+1)
	if r.meta.uuidPK {
		args = append(args, pkField.String())
	} else {
		args = append(args, pkField.Int())
	}
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, hookAfterUpdate)
	}
	return nil
}

// UpdateByID 按主键更新指定列 + updated_at 自动维护（批量更新也更新时间戳，
// 文档 04 §2.6）；0 行 → errs.ErrNotFound。
func (r *Repository[T]) UpdateByID(ctx context.Context, id any, data map[string]any) error {
	database.CheckGuard(ctx, r.exec)
	if len(data) == 0 {
		return errs.NewError("invalid_argument", "UpdateByID 数据不能为空")
	}
	sets, args, n, err := r.updateSetClause(data)
	if err != nil {
		return err
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(n+1)
	args = append(args, id)
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	if tag.RowsAffected() == 0 {
		return errs.ErrNotFound
	}
	return nil
}

// updateSetClause 构造 UPDATE 的 SET 子句与参数（列排序确定性；拒绝主键/
// 软删除/自动维护时间戳列，避免重复 SET 与不确定 SQL——P2-01）。
func (r *Repository[T]) updateSetClause(data map[string]any) (sets []string, args []any, n int, err error) {
	keys := make([]string, 0, len(data))
	for col := range data {
		keys = append(keys, col)
	}
	sort.Strings(keys)
	sets = make([]string, 0, len(keys)+1)
	args = make([]any, 0, len(keys)+1)
	for _, col := range keys {
		v := data[col]
		if _, ok := r.meta.colIndex[col]; !ok {
			return nil, nil, 0, errs.NewError("invalid_argument", "orm: 未知列 "+col)
		}
		if col == r.meta.pkCol || col == r.meta.deleted {
			return nil, nil, 0, errs.NewError("invalid_argument", "orm: 禁止更新主键/软删除列")
		}
		if col == r.meta.created || col == r.meta.updated {
			return nil, nil, 0, errs.NewError("invalid_argument", "orm: 禁止更新自动维护时间戳列 "+col)
		}
		n++
		sets = append(sets, r.qIdent(col)+" = "+r.ph(n))
		args = append(args, v)
	}
	if r.meta.updated != "" {
		n++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(n))
		args = append(args, time.Now().UTC())
	}
	return sets, args, n, nil
}

// updateSetsByIDs 构造批量 UPDATE 的 SET 子句与参数（updated_at 自动
// 维护，docs/04 §2.6）；列白名单/禁改列校验与 UpdateByID 同款。
func (r *Repository[T]) updateSetsByIDs(data map[string]any) (sets []string, args []any, n int, err error) {
	if len(data) == 0 {
		return nil, nil, 0, errs.NewError("invalid_argument", "UpdateByIDs 数据不能为空")
	}
	return r.updateSetClause(data)
}

// UpdateByIDs 按主键集合批量更新指定列 + updated_at 自动维护（v1.4.0 B2）。
// **返回受影响行数**——部分命中（部分 ID 不存在/已软删）不报错，与
// UpdateByID 的 0 行 → ErrNotFound 语义刻意区分（ADR-017）；
// 不触发 Hooks。ids 为空 → (0, nil)。
func (r *Repository[T]) UpdateByIDs(ctx context.Context, ids []any, data map[string]any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	if len(ids) == 0 {
		return 0, nil
	}
	sets, args, n, err := r.updateSetsByIDs(data)
	if err != nil {
		return 0, err
	}
	in := make([]string, 0, len(ids))
	for i, id := range ids {
		in = append(in, r.ph(n+1+i))
		args = append(args, id)
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) +
		" WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ")"
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}
