package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// Save 主键为零值 → 插入（Create 全语义含钩子）；否则全字段更新
// + updated_at 自动维护（文档 04 §5.3，语义必须在使用文档写明）。
// 更新 0 行视为资源不存在 → errs.ErrNotFound。
func (r *Repository[T]) Save(ctx context.Context, m *T) error {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
	if m == nil {
		return errs.NewError("invalid_argument", "orm: Save 模型不能为 nil")
	}
	rv := deref(reflect.ValueOf(m))
	if r.tenantScoped() {
		if err := r.bindTenantValue(rv, tid); err != nil {
			return err
		}
	}
	pkField := fieldByIndex(rv, r.meta.pkIndex)
	var pkZero bool
	var pkArg any
	if r.meta.uuidPK {
		pkArg = pkField.String()
		pkZero = pkArg == ""
	} else {
		n, ok := fieldInt64Value(pkField)
		if !ok {
			return errs.NewError("invalid_argument", "orm: 主键值超出 int64 范围")
		}
		pkArg = n
		pkZero = n == 0
	}
	if pkZero {
		return r.Create(ctx, m)
	}
	if r.versionScoped() {
		return r.saveVersioned(ctx, m, rv, tid)
	}
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return err
		}
	}
	if r.tenantScoped() {
		if err := r.verifyTenantValue(rv, tid); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, now)
	}
	cols, args := r.meta.insertValues(rv)
	// 修复（v1.2.0，真实 PG 环境暴露的 M4 潜伏缺陷）：updated_at 由下方
	// 统一分支赋值；created_at 不随 Save 更新——从 SET 列排除，避免重复赋值。
	filtered := make([]string, 0, len(cols))
	fargs := make([]any, 0, len(args))
	for i, c := range cols {
		if c == r.meta.updated || c == r.meta.created || (r.tenantScoped() && c == r.tenantCol) {
			continue
		}
		filtered = append(filtered, c)
		fargs = append(fargs, r.normalizeTenantArg(c, args[i]))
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
		args = append(args, now)
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(argN+1)
	args = append(args, pkArg)
	nextPh := argN + 2
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	if r.tenantScoped() {
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(nextPh)
		args = append(args, tid)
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

// saveVersioned 执行版本化 Save 更新分支（ADR-049）：期望版本来自模型字段，
// 更新成功回填 RETURNING 版本，0 行按存在性区分冲突/不存在。
func (r *Repository[T]) saveVersioned(ctx context.Context, m *T, rv reflect.Value, tid string) error {
	expected, err := r.versionAt(rv)
	if err != nil {
		return err
	}
	if r.hooks != nil {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return err
		}
	}
	if r.tenantScoped() {
		if err := r.verifyTenantValue(rv, tid); err != nil {
			return err
		}
	}
	if err := r.verifyVersionUnchanged(rv, expected); err != nil {
		return err
	}
	if err := r.finishVersionedSave(ctx, rv, tid, expected, time.Now().UTC()); err != nil {
		return err
	}
	if r.hooks != nil {
		return r.hooks.run(ctx, m, hookAfterUpdate)
	}
	return nil
}

func (r *Repository[T]) finishVersionedSave(ctx context.Context, rv reflect.Value, tid string, expected int64, now time.Time) error {
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, now)
	}
	cols, args := r.meta.insertValues(rv)
	filtered := make([]string, 0, len(cols))
	fargs := make([]any, 0, len(args))
	for i, c := range cols {
		if c == r.meta.updated || c == r.meta.created || (r.tenantScoped() && c == r.tenantCol) || c == r.versionCol {
			continue
		}
		filtered = append(filtered, c)
		fargs = append(fargs, r.normalizeTenantArg(c, args[i]))
	}
	pkField := fieldByIndex(rv, r.meta.pkIndex)
	var pkArg any
	if r.meta.uuidPK {
		pkArg = pkField.String()
	} else {
		n, ok := fieldInt64Value(pkField)
		if !ok {
			return errs.NewError("invalid_argument", "orm: 主键值超出 int64 范围")
		}
		pkArg = n
	}
	affected, nv, err := r.execColumnUpdate(ctx, pkArg, filtered, fargs, tid, &expected, now)
	if err != nil {
		return err
	}
	if affected == 0 {
		return r.classifyVersionMiss(ctx, pkArg, tid)
	}
	if err := r.setVersionAt(rv, nv); err != nil {
		return err
	}
	return nil
}

// UpdateByID 按主键更新指定列 + updated_at 自动维护（批量更新也更新时间戳，
// 文档 04 §2.6）；0 行 → errs.ErrNotFound。
// v1.7.15 起若注册 BeforeUpdate/AfterUpdate 钩子：先读取目标行并把 data 应用到
// 模型后触发 BeforeUpdate（钩子对 data 涉及列的修改回写 UPDATE），写入后触发
// AfterUpdate；目标不存在/已软删仍返回 ErrNotFound（不触发钩子）。
func (r *Repository[T]) UpdateByID(ctx context.Context, id any, data map[string]any) error {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return terr
	}
	if len(data) == 0 {
		return errs.NewError("invalid_argument", "UpdateByID 数据不能为空")
	}
	if r.versionScoped() {
		return r.updateByIDVersioned(ctx, id, data, tid)
	}
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		return r.updateByIDHooks(ctx, id, data, tid)
	}
	return r.updateByIDRaw(ctx, id, data, tid)
}

// updateByIDVersioned 版本化 UpdateByID：data 必须包含版本列作为期望版本，版本列不入 SET。
func (r *Repository[T]) updateByIDVersioned(ctx context.Context, id any, data map[string]any, tid string) error {
	stripped, expected, err := extractExpectedVersion(data, r.versionCol)
	if err != nil {
		return err
	}
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		return r.updateByIDVersionedHooks(ctx, id, stripped, tid, expected)
	}
	cols, vals, err := r.validateWriteColumns(stripped)
	if err != nil {
		return err
	}
	affected, _, err := r.execColumnUpdate(ctx, id, cols, vals, tid, &expected, time.Time{})
	if err != nil {
		return err
	}
	if affected == 0 {
		return r.classifyVersionMiss(ctx, id, tid)
	}
	return nil
}

func (r *Repository[T]) updateByIDVersionedHooks(ctx context.Context, id any, data map[string]any, tid string, expected int64) error {
	m, err := r.Find(ctx, id)
	if err != nil {
		return err
	}
	rv := deref(reflect.ValueOf(m))
	cur, err := r.versionAt(rv)
	if err != nil {
		return err
	}
	if cur != expected {
		return r.versionConflictErr()
	}
	eff, baseline, err := r.validateAndApplyData(m, data)
	if err != nil {
		return err
	}
	if r.hooks.has(hookBeforeUpdate) {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return err
		}
	}
	if r.tenantScoped() {
		if err := r.verifyTenantValue(rv, tid); err != nil {
			return err
		}
	}
	if err := r.verifyVersionUnchanged(rv, expected); err != nil {
		return err
	}
	eff = r.collectHookData(m, eff, baseline)
	cols, vals, err := r.validateWriteColumns(eff)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	affected, nv, err := r.execColumnUpdate(ctx, id, cols, vals, tid, &expected, now)
	if err != nil {
		return err
	}
	if affected == 0 {
		return r.classifyVersionMiss(ctx, id, tid)
	}
	if err := r.setVersionAt(rv, nv); err != nil {
		return err
	}
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, now)
	}
	if r.hooks.has(hookAfterUpdate) {
		return r.hooks.run(ctx, m, hookAfterUpdate)
	}
	return nil
}

func (r *Repository[T]) updateByIDRaw(ctx context.Context, id any, data map[string]any, tid string) error {
	n, err := r.updateByIDRows(ctx, id, data, tid, time.Now().UTC())
	if err != nil {
		return err
	}
	if n == 0 {
		return errs.ErrNotFound
	}
	return nil
}

// updateByIDRows 执行单行 UPDATE，返回受影响行数（0 = 不存在/已软删/跨租户）。
func (r *Repository[T]) updateByIDRows(ctx context.Context, id any, data map[string]any, tid string, now time.Time) (int64, error) {
	sets, args, n, err := r.updateSetClause(data, now)
	if err != nil {
		return 0, err
	}
	sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) + " WHERE " + r.qIdent(r.meta.pkCol) + " = " + r.ph(n+1)
	args = append(args, id)
	nextPh := n + 2
	if r.meta.deleted != "" {
		sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
	}
	if r.tenantScoped() {
		sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(nextPh)
		args = append(args, tid)
	}
	tag, err := r.execSQL(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

func (r *Repository[T]) updateByIDHooks(ctx context.Context, id any, data map[string]any, tid string) error {
	m, err := r.Find(ctx, id)
	if err != nil {
		return err
	}
	eff, baseline, err := r.validateAndApplyData(m, data)
	if err != nil {
		return err
	}
	if r.hooks.has(hookBeforeUpdate) {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return err
		}
	}
	eff = r.collectHookData(m, eff, baseline)
	now := time.Now().UTC()
	n, err := r.updateByIDRows(ctx, id, eff, tid, now)
	if err != nil {
		return err
	}
	if n == 0 {
		return errs.ErrNotFound
	}
	if r.meta.updated != "" {
		setTime(deref(reflect.ValueOf(m)), r.meta.updatedI, now)
	}
	if r.hooks.has(hookAfterUpdate) {
		return r.hooks.run(ctx, m, hookAfterUpdate)
	}
	return nil
}

// validateAndApplyData 校验 data 列（与 updateSetClause 同规则）并写入模型供钩子观察。
// 返回待回写的列集合副本（钩子修改模型后由 collectHookData 提取）。
func (r *Repository[T]) validateAndApplyData(m *T, data map[string]any) (map[string]any, map[string]any, error) {
	keys := make([]string, 0, len(data))
	for col := range data {
		keys = append(keys, col)
	}
	sort.Strings(keys)
	rv := deref(reflect.ValueOf(m))
	for _, col := range keys {
		idx, ok := r.meta.colIndex[col]
		if !ok {
			return nil, nil, errs.NewError("invalid_argument", "orm: 未知列 "+col)
		}
		if col == r.meta.pkCol || col == r.meta.deleted {
			return nil, nil, errs.NewError("invalid_argument", "orm: 禁止更新主键/软删除列")
		}
		if col == r.meta.created || col == r.meta.updated {
			return nil, nil, errs.NewError("invalid_argument", "orm: 禁止更新自动维护时间戳列 "+col)
		}
		if r.tenantScoped() && col == r.tenantCol {
			return nil, nil, errs.NewError("invalid_argument", "orm: 禁止更新租户列 "+col)
		}
		if r.versionScoped() && col == r.versionCol {
			return nil, nil, errs.NewError("invalid_argument", "orm: 禁止更新版本列 "+col)
		}
		fv := fieldByIndex(rv, idx)
		if data[col] == nil {
			if fv.CanSet() {
				fv.Set(reflect.Zero(fv.Type()))
			}
			continue
		}
		if err := setValue(fv, data[col]); err != nil {
			return nil, nil, err
		}
	}
	eff := make(map[string]any, len(data))
	baseline := make(map[string]any, len(data))
	for _, col := range keys {
		eff[col] = data[col]
		idx := r.meta.colIndex[col]
		f := fieldByIndex(rv, idx)
		if f.IsValid() && f.CanInterface() {
			baseline[col] = f.Interface()
		}
	}
	return eff, baseline, nil
}

// collectHookData 将钩子对 data 涉及列的修改从模型回写到更新参数；
// 钩子未修改的列（含原始 nil）保留调用方传入值，避免 SQL NULL 被零值覆盖。
func (r *Repository[T]) collectHookData(m *T, eff, baseline map[string]any) map[string]any {
	rv := deref(reflect.ValueOf(m))
	out := make(map[string]any, len(eff))
	for col, orig := range eff {
		idx, ok := r.meta.colIndex[col]
		if !ok {
			out[col] = orig
			continue
		}
		f := fieldByIndex(rv, idx)
		if !f.IsValid() || !f.CanInterface() {
			out[col] = orig
			continue
		}
		cur := f.Interface()
		if base, ok := baseline[col]; ok && reflect.DeepEqual(cur, base) {
			out[col] = orig
		} else {
			out[col] = cur
		}
	}
	return out
}

// UpdateByIDs 按主键集合批量更新指定列 + updated_at 自动维护（v1.4.0 B2）。
// **返回受影响行数**——部分命中（部分 ID 不存在/已软删）不报错，与
// UpdateByID 的 0 行 → ErrNotFound 语义刻意区分（ADR-017）；ids 为空 → (0, nil)。
// v1.7.15 起若注册 BeforeUpdate/AfterUpdate：仅对实际存在的行逐条触发钩子并逐行
// UPDATE（不再单条批量 SQL；部分写入失败时返回已生效行数与错误）。
func (r *Repository[T]) UpdateByIDs(ctx context.Context, ids []any, data map[string]any) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
	if r.versionScoped() {
		return 0, errs.NewError("invalid_argument", "orm: 版本化仓储不支持 UpdateByIDs，请逐行使用 UpdateByID/UpdatePatch/UpdateChanged")
	}
	if len(ids) == 0 {
		return 0, nil
	}
	ids = dedupeIDs(ids)
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		if len(data) == 0 {
			return 0, errs.NewError("invalid_argument", "UpdateByIDs 数据不能为空")
		}
		if _, _, _, err := r.updateSetClause(data, time.Now().UTC()); err != nil {
			return 0, err
		}
		return r.updateByIDsWithHooks(ctx, ids, data, tid)
	}
	return r.updateByIDsRaw(ctx, ids, data, tid)
}

// maxBatchIDs 单条批量写 SQL 的 ID 上限（与 database.WhereIn 上限一致）。
const maxBatchIDs = 5000

// batchIDChunkSize 按方言参数上限与固定 SET/租户参数预算计算单块 ID 数。
func batchIDChunkSize(fixedParams, extraParams int) int {
	n := 65535 - fixedParams - extraParams
	if n > maxBatchIDs {
		n = maxBatchIDs
	}
	if n < 1 {
		n = 1
	}
	return n
}

// dedupeIDs 去重批量主键并保持首次出现顺序，避免跨块重复更新/删除。
func dedupeIDs(ids []any) []any {
	if len(ids) < 2 {
		return ids
	}
	seen := make(map[any]struct{}, len(ids))
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		key := id
		if id != nil {
			if t := reflect.TypeOf(id); !t.Comparable() {
				key = fmt.Sprintf("%T:%v", id, id)
			}
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (r *Repository[T]) updateByIDsRaw(ctx context.Context, ids []any, data map[string]any, tid string) (int64, error) {
	sets, baseArgs, n, err := r.updateSetsByIDs(data, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	extra := 0
	if r.tenantScoped() {
		extra = 1
	}
	chunk := batchIDChunkSize(n, extra)
	var affected int64
	for start := 0; start < len(ids); start += chunk {
		end := min(start+chunk, len(ids))
		batch := ids[start:end]
		args := make([]any, 0, n+len(batch)+extra)
		args = append(args, baseArgs...)
		in := make([]string, 0, len(batch))
		for i, id := range batch {
			in = append(in, r.ph(n+1+i))
			args = append(args, id)
		}
		sql := "UPDATE " + r.qIdent(r.meta.table) + " SET " + joinCols(sets) +
			" WHERE " + r.qIdent(r.meta.pkCol) + " IN (" + joinCols(in) + ")"
		if r.meta.deleted != "" {
			sql += " AND " + r.qIdent(r.meta.deleted) + " IS NULL"
		}
		if r.tenantScoped() {
			sql += " AND " + r.qIdent(r.tenantCol) + " = " + r.ph(n+len(batch)+1)
			args = append(args, tid)
		}
		tag, err := r.execSQL(ctx, sql, args...)
		if err != nil {
			return affected, wrapDB(err)
		}
		affected += tag.RowsAffected()
	}
	return affected, nil
}

func (r *Repository[T]) updateByIDsWithHooks(ctx context.Context, ids []any, data map[string]any, tid string) (int64, error) {
	var affected int64
	for _, id := range ids {
		m, err := r.Find(ctx, id)
		if errors.Is(err, errs.ErrNotFound) {
			continue
		}
		if err != nil {
			return affected, err
		}
		eff, baseline, err := r.validateAndApplyData(m, data)
		if err != nil {
			return affected, err
		}
		if r.hooks.has(hookBeforeUpdate) {
			if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
				return affected, err
			}
		}
		eff = r.collectHookData(m, eff, baseline)
		now := time.Now().UTC()
		n, err := r.updateByIDRows(ctx, id, eff, tid, now)
		if err != nil {
			return affected, err
		}
		if n == 0 {
			continue
		}
		if r.meta.updated != "" {
			setTime(deref(reflect.ValueOf(m)), r.meta.updatedI, now)
		}
		affected += n
		if r.hooks.has(hookAfterUpdate) {
			if err := r.hooks.run(ctx, m, hookAfterUpdate); err != nil {
				return affected, err
			}
		}
	}
	return affected, nil
}

// validateWriteColumns 校验列白名单并返回按列名排序的列/值（ADR-049）。
func (r *Repository[T]) validateWriteColumns(data map[string]any) ([]string, []any, error) {
	keys := make([]string, 0, len(data))
	for col := range data {
		keys = append(keys, col)
	}
	sort.Strings(keys)
	vals := make([]any, len(keys))
	for i, col := range keys {
		if err := r.validateMutableColumn(col); err != nil {
			return nil, nil, err
		}
		vals[i] = data[col]
	}
	return keys, vals, nil
}

// updateSetClause 构造 UPDATE 的 SET 子句与参数（列排序确定性；拒绝主键/
// 软删除/自动维护时间戳列，避免重复 SET 与不确定 SQL——P2-01）。
func (r *Repository[T]) updateSetClause(data map[string]any, now time.Time) (sets []string, args []any, n int, err error) {
	if len(data) == 0 {
		return nil, nil, 0, errs.NewError("invalid_argument", "orm: 更新数据不能为空")
	}
	cols, vals, verr := r.validateWriteColumns(data)
	if verr != nil {
		return nil, nil, 0, verr
	}
	sets = make([]string, 0, len(cols)+1)
	args = make([]any, 0, len(cols)+1)
	for i, col := range cols {
		n++
		sets = append(sets, r.qIdent(col)+" = "+r.ph(n))
		args = append(args, vals[i])
	}
	if r.meta.updated != "" {
		n++
		sets = append(sets, r.qIdent(r.meta.updated)+" = "+r.ph(n))
		args = append(args, now)
	}
	return sets, args, n, nil
}

// updateSetsByIDs 构造批量 UPDATE 的 SET 子句与参数（updated_at 自动
// 维护，docs/04 §2.6）；列白名单/禁改列校验与 UpdateByID 同款。
func (r *Repository[T]) updateSetsByIDs(data map[string]any, now time.Time) (sets []string, args []any, n int, err error) {
	if len(data) == 0 {
		return nil, nil, 0, errs.NewError("invalid_argument", "UpdateByIDs 数据不能为空")
	}
	return r.updateSetClause(data, now)
}
