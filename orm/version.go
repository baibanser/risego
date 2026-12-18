package orm

import (
	"context"
	"reflect"
	"sort"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// WithVersionColumn 声明仓储的乐观锁版本列（ADR-049）。
// 列字段必须为整型且不能是主键/软删除/时间戳/租户列；未配置时所有既有写方法行为不变。
func WithVersionColumn[T any](col string) RepositoryOption[T] {
	return func(o *modelOpts[T]) { o.versionCol = col; o.versionSet = true }
}

func resolveVersionColumn(m *metaData, col, tenantCol string) ([]int, error) {
	if col == "" {
		return nil, errs.NewError("invalid_argument", "orm: 版本列名不能为空")
	}
	if !validIdent(col) {
		return nil, errs.NewError("invalid_argument", "orm: 版本列名非法: "+col)
	}
	idx, ok := m.colIndex[col]
	if !ok {
		return nil, errs.NewError("invalid_argument", "orm: 版本列 "+col+" 不存在于模型 "+m.typ.String())
	}
	if col == m.pkCol || col == m.deleted || col == m.created || col == m.updated || (tenantCol != "" && col == tenantCol) {
		return nil, errs.NewError("invalid_argument", "orm: 版本列不能使用主键/软删除/时间戳/租户列 "+col)
	}
	fv := fieldByIndex(reflect.New(m.typ).Elem(), idx)
	if !fv.IsValid() || !isIntKind(fv.Kind()) {
		return nil, errs.NewError("invalid_argument", "orm: 版本列 "+col+" 对应字段必须为整型")
	}
	return idx, nil
}

// WriteOption 配置新的类型化写 API（UpdateChanged/UpdatePatch/UpdateFields）。
type WriteOption func(*writeOptions)

type writeOptions struct {
	expectedVersion *int64
}

// ExpectVersion 指定乐观锁期望版本；版本化仓储的新写 API 必须显式提供。
func ExpectVersion(v int64) WriteOption {
	return func(o *writeOptions) {
		vv := v
		o.expectedVersion = &vv
	}
}

func resolveWriteOptions(versioned bool, opts []WriteOption) (*int64, error) {
	o := writeOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if versioned {
		if o.expectedVersion == nil {
			return nil, errs.NewError("invalid_argument", "orm: 版本化仓储必须通过 ExpectVersion 提供期望版本")
		}
		if *o.expectedVersion < 0 {
			return nil, errs.NewError("invalid_argument", "orm: ExpectVersion 不能为负")
		}
		return o.expectedVersion, nil
	}
	if o.expectedVersion != nil {
		return nil, errs.NewError("invalid_argument", "orm: 未启用 WithVersionColumn 时不能使用 ExpectVersion")
	}
	return nil, nil
}

func (r *Repository[T]) versionScoped() bool { return r.versionCol != "" }

func versionIntAt(rv reflect.Value, idx []int, col string) (int64, error) {
	f := fieldByIndex(rv, idx)
	if !f.IsValid() || !isIntKind(f.Kind()) {
		return 0, errs.NewError("internal_error", "orm: 版本列 "+col+" 字段不可读取")
	}
	n, ok := fieldInt64Value(f)
	if !ok {
		return 0, errs.NewError("invalid_argument", "orm: 版本列 "+col+" 值超出 int64 范围")
	}
	return n, nil
}

func (r *Repository[T]) versionAt(rv reflect.Value) (int64, error) {
	return versionIntAt(rv, r.versionIdx, r.versionCol)
}

func (r *Repository[T]) setVersionAt(rv reflect.Value, v int64) error {
	f := fieldByIndex(rv, r.versionIdx)
	if !f.IsValid() || !f.CanSet() || !isIntKind(f.Kind()) {
		return errs.NewError("internal_error", "orm: 版本列 "+r.versionCol+" 字段不可写")
	}
	if v < 0 {
		return errs.NewError("invalid_argument", "orm: 版本号不能为负")
	}
	switch f.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if f.OverflowInt(v) {
			return errs.NewError("invalid_argument", "orm: 版本列 "+r.versionCol+" 溢出")
		}
		f.SetInt(v)
	default:
		u := uint64(v)
		if f.OverflowUint(u) {
			return errs.NewError("invalid_argument", "orm: 版本列 "+r.versionCol+" 溢出")
		}
		f.SetUint(u)
	}
	return nil
}

func (r *Repository[T]) verifyVersionUnchanged(rv reflect.Value, expected int64) error {
	if !r.versionScoped() {
		return nil
	}
	cur, err := r.versionAt(rv)
	if err != nil {
		return err
	}
	if cur != expected {
		return errs.NewError("invalid_argument", "orm: 钩子/调用不得修改版本列 "+r.versionCol)
	}
	return nil
}

func versionFromAny(v any) (int64, error) {
	n, ok := toInt64(v)
	if !ok {
		return 0, errs.NewError("invalid_argument", "orm: 版本值必须为整型")
	}
	if n < 0 {
		return 0, errs.NewError("invalid_argument", "orm: 版本值不能为负")
	}
	return n, nil
}

func (r *Repository[T]) versionConflictErr() error {
	return errs.ErrConflict.
		WithMeta("reason", "version_conflict").
		WithMeta("column", r.versionCol)
}

// classifyVersionMiss 在版本化 UPDATE 影响 0 行时区分版本冲突与不存在/软删除/跨租户。
// 该分类是失败后的补充查询（存在竞态），仅用于错误语义，不作为写条件。
func (r *Repository[T]) classifyVersionMiss(ctx context.Context, id any, tid string) error {
	args := []any{id}
	ph := 2
	sql := "SELECT 1 FROM " + r.qIdent(r.meta.table) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(1)
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	if r.tenantScoped() {
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(ph)
		ph++
		args = append(args, tid)
	}
	sql += " LIMIT 1"
	rows, err := r.queryWriteRows(ctx, sql, args...)
	if err != nil {
		return wrapDB(err)
	}
	defer rows.Close()
	if rows.Next() {
		return r.versionConflictErr()
	}
	if err := rows.Err(); err != nil {
		return wrapDB(err)
	}
	return errs.ErrNotFound
}

// queryWriteRows 写语句 RETURNING/冲突分类查询：走 ObservedExecutor 观测但不计入 N+1 读统计。
func (r *Repository[T]) queryWriteRows(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	if oe, ok := r.exec.(database.ObservedExecutor); ok {
		return oe.QueryObserved(ctx, r.meta.table, sqlStr, args...)
	}
	return r.exec.Query(ctx, sqlStr, args...)
}

// execColumnUpdate 构造并执行单行列更新（支持租户 WHERE、自动 updated_at、乐观锁 + RETURNING version）。
// cols/vals 不得包含主键、软删除、时间戳、租户与版本列（调用方已校验）。
func (r *Repository[T]) execColumnUpdate(ctx context.Context, id any, cols []string, vals []any, tid string, expected *int64, now time.Time) (affected int64, newVersion int64, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	args := make([]any, 0, len(cols)+4)
	sets := make([]string, 0, len(cols)+2)
	for i, c := range cols {
		args = append(args, r.normalizeTenantArg(c, vals[i]))
		sets = append(sets, r.qIdent(c)+" = "+r.ph(len(args)))
	}
	if r.meta.updated != "" {
		args = append(args, now)
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(len(args)))
	}
	if expected != nil {
		if !r.versionScoped() {
			return 0, 0, errs.NewError("invalid_argument", "orm: 未启用版本列")
		}
		q := r.qIdent(r.versionCol)
		sets = append(sets, q+" = "+q+" + 1")
	}
	if len(sets) == 0 {
		return 0, 0, errs.NewError("invalid_argument", "orm: 更新列不能为空")
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(len(args)+1)
	args = append(args, id)
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	if r.tenantScoped() {
		args = append(args, tid)
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(len(args))
	}
	if expected != nil {
		args = append(args, *expected)
		sql += " AND " + r.qIdent(r.versionCol) + " = " + r.ph(len(args))
		sql += " RETURNING " + r.qIdent(r.versionCol)
		rows, qerr := r.queryWriteRows(ctx, sql, args...)
		if qerr != nil {
			return 0, 0, wrapDB(qerr)
		}
		defer rows.Close()
		if !rows.Next() {
			if rerr := rows.Err(); rerr != nil {
				return 0, 0, wrapDB(rerr)
			}
			return 0, 0, nil
		}
		vvals, verr := rows.Values()
		if verr != nil {
			return 0, 0, wrapDB(verr)
		}
		if len(vvals) == 0 {
			return 0, 0, errs.NewError("internal_error", "orm: UPDATE RETURNING 未返回版本列")
		}
		nv, nerr := toInt64(vvals[0])
		if !nerr {
			return 0, 0, errs.NewError("internal_error", "orm: UPDATE RETURNING 版本列类型非法")
		}
		return 1, nv, nil
	}
	tag, xerr := r.execSQL(ctx, sql, args...)
	if xerr != nil {
		return 0, 0, wrapDB(xerr)
	}
	return tag.RowsAffected(), 0, nil
}

// finishZeroRow 将版本化/非版本化 0 行结果转换错误。
func (r *Repository[T]) finishZeroRow(ctx context.Context, id any, tid string, expected *int64) error {
	if expected != nil {
		return r.classifyVersionMiss(ctx, id, tid)
	}
	return errs.ErrNotFound
}

// extractExpectedVersion 从 UpdateByID 的 data 中提取版本列作为期望版本，并返回不含版本列的副本。
func extractExpectedVersion(data map[string]any, versionCol string) (map[string]any, int64, error) {
	v, ok := data[versionCol]
	if !ok {
		return nil, 0, errs.NewError("invalid_argument", "orm: 版本化仓储 UpdateByID 的 data 必须包含版本列 "+versionCol+" 作为期望版本")
	}
	expected, err := versionFromAny(v)
	if err != nil {
		return nil, 0, err
	}
	cp := make(map[string]any, len(data)-1)
	for k, val := range data {
		if k == versionCol {
			continue
		}
		cp[k] = val
	}
	if len(cp) == 0 {
		return nil, 0, errs.NewError("invalid_argument", "orm: UpdateByID 数据不能为空")
	}
	return cp, expected, nil
}

// sortedColumnValues 将列值 map 排序为 SQL 构造所需的确定性切片。
func sortedColumnValues(data map[string]any) ([]string, []any) {
	cols := make([]string, 0, len(data))
	for c := range data {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	vals := make([]any, len(cols))
	for i, c := range cols {
		vals[i] = data[c]
	}
	return cols, vals
}
