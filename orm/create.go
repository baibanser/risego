package orm

import (
	"context"
	"fmt"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"reflect"
	"time"
)

// ---- 写路径 ----

// Create 插入并回填主键与时间戳（文档 04 §5.3）。
// PostgreSQL：INSERT ... RETURNING 主键（uuidPK 由 DB 端 gen_random_uuid() 生成）。
func (r *Repository[T]) Create(ctx context.Context, m *T) error {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
	if m == nil {
		return errs.NewError("invalid_argument", "orm: Create 模型不能为 nil")
	}
	rv := deref(reflect.ValueOf(m))
	if r.tenantScoped() {
		if err := r.bindTenantValue(rv, tid); err != nil {
			return err
		}
	}
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, hookBeforeCreate); err != nil {
			return err
		}
	}
	if r.tenantScoped() {
		if err := r.verifyTenantValue(rv, tid); err != nil {
			return err
		}
	}
	now := time.Now().UTC() // D19：统一 UTC，同一操作复用单一时间戳
	if r.meta.created != "" {
		setTimeIfZero(rv, r.meta.createdI, now)
	}
	if r.meta.updated != "" {
		setTimeIfZero(rv, r.meta.updatedI, now)
	}
	cols, args, omittedDefaults := r.meta.insertValuesForInsert(rv)
	for i, c := range cols {
		args[i] = r.normalizeTenantArg(c, args[i])
	}
	returning := r.qIdent(r.meta.pkCol)
	if len(omittedDefaults) > 0 {
		returning += ", " + joinQuotedCols(omittedDefaults)
	}
	var sql string
	if len(cols) == 0 {
		sql = "INSERT INTO " + r.qIdent(r.meta.table) + " DEFAULT VALUES RETURNING " + returning
	} else {
		ph := make([]string, len(cols))
		for i := range ph {
			ph[i] = "$" + itoa(i+1)
		}
		sql = "INSERT INTO " + r.qIdent(r.meta.table) + " (" + joinQuotedCols(cols) + ") VALUES (" + joinCols(ph) + ") RETURNING " + returning
	}
	rows, err := r.queryRows(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if rows.Err() != nil {
			return wrapDB(rows.Err())
		}
		return errs.NewError("internal_error", "orm: INSERT RETURNING 未返回主键")
	}
	vals, verr := rows.Values()
	if verr != nil {
		return wrapDB(verr)
	}
	if len(vals) == 0 {
		return errs.NewError("internal_error", "orm: INSERT RETURNING 未返回主键")
	}
	if err := setValue(fieldByIndex(rv, r.meta.pkIndex), vals[0]); err != nil {
		return errs.Wrap(err, "internal_error", "orm: 主键回填失败")
	}
	for i, col := range omittedDefaults {
		if i+1 >= len(vals) {
			return errs.NewError("internal_error",
				fmt.Sprintf("orm: INSERT RETURNING 缺少默认列 %q 的回填值", col))
		}
		idx, ok := r.meta.colIndex[col]
		if !ok {
			continue
		}
		if err := setValue(fieldByIndex(rv, idx), vals[i+1]); err != nil {
			return errs.Wrap(err, "internal_error", fmt.Sprintf("orm: 默认列 %q 回填失败", col))
		}
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, hookAfterCreate)
	}
	return nil
}

// CreateAll 批量插入（v1.4.0 B2）：列集按 meta.cols 顺序（带 default 标签且所有行
// 均为零值的列省略，保持各行列键一致），created_at/updated_at 为零值时自动填充
// （docs/04 §2.6）；主键由 DB 默认/自增/uuidPK 默认值填充（不回填）；
// v1.7.15 起逐项触发 BeforeCreate/AfterCreate 钩子（Before 全部成功后写入；
// After 在写入后逐项执行，首错中止后续；非事务 After 错误不回滚已写入行）。
// 空切片返回 (0, nil)；500 行分块由 database 层 InsertAll 负责。
func (r *Repository[T]) CreateAll(ctx context.Context, models []*T) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
	if len(models) == 0 {
		return 0, nil
	}
	rvs := make([]reflect.Value, len(models))
	for i, m := range models {
		if m == nil {
			return 0, errs.NewError("invalid_argument",
				fmt.Sprintf("CreateAll 不允许 nil 模型（第 %d 个）", i+1))
		}
		rv := deref(reflect.ValueOf(m))
		if r.tenantScoped() {
			if err := r.bindTenantValue(rv, tid); err != nil {
				return 0, err
			}
		}
		rvs[i] = rv
	}
	if r.hooks.has(hookBeforeCreate) {
		for _, m := range models {
			if err := r.hooks.run(ctx, m, hookBeforeCreate); err != nil {
				return 0, err
			}
		}
	}
	if r.tenantScoped() {
		for _, rv := range rvs {
			if err := r.verifyTenantValue(rv, tid); err != nil {
				return 0, err
			}
		}
	}
	now := time.Now().UTC()
	for _, rv := range rvs {
		if r.meta.created != "" {
			setTimeIfZero(rv, r.meta.createdI, now)
		}
		if r.meta.updated != "" {
			setTimeIfZero(rv, r.meta.updatedI, now)
		}
	}
	// default 列：仅当所有行的值均为零时才从批量 INSERT 省略，保证各行列键一致。
	omitDefaults := map[string]bool{}
	for _, col := range r.meta.cols {
		if !r.meta.defaults[col] {
			continue
		}
		idx, ok := r.meta.colIndex[col]
		if !ok {
			continue
		}
		allZero := true
		for _, rv := range rvs {
			if !fieldByIndex(rv, idx).IsZero() {
				allZero = false
				break
			}
		}
		if allZero {
			omitDefaults[col] = true
		}
	}
	rows := make([]map[string]any, 0, len(models))
	for _, rv := range rvs {
		cols, args := r.meta.insertValuesForCreateAll(rv, omitDefaults)
		row := make(map[string]any, len(cols))
		for j, c := range cols {
			row[c] = r.normalizeTenantArg(c, args[j])
		}
		rows = append(rows, row)
	}
	qb := r.exec.Table(r.meta.table)
	n, err := qb.InsertAll(ctx, rows)
	if err != nil {
		return n, err
	}
	if r.hooks.has(hookAfterCreate) {
		for _, m := range models {
			if herr := r.hooks.run(ctx, m, hookAfterCreate); herr != nil {
				return n, herr
			}
		}
	}
	return n, nil
}

// setTimeIfZero 时间戳字段为零值时填充（CreateAll 语义：不覆盖业务已设值）。
func setTimeIfZero(rv reflect.Value, idx []int, t time.Time) {
	if fieldByIndex(rv, idx).IsZero() {
		setTime(rv, idx, t)
	}
}
