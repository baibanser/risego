package orm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// ---- 类型化写载体（ADR-049） ----

type optionalKind uint8

const (
	optionalNone optionalKind = iota
	optionalSome
	optionalNull
)

// Optional[T] 表示更新补丁字段的三态：未设置 / 设置值 / 显式 SQL NULL。
type Optional[T any] struct {
	kind  optionalKind
	value T
}

// None 返回未设置状态的 Optional（零值同义）。
func None[T any]() Optional[T] { return Optional[T]{} }

// Some 返回设置为 v 的 Optional。
func Some[T any](v T) Optional[T] { return Optional[T]{kind: optionalSome, value: v} }

// Null 返回显式 SQL NULL 的 Optional。
func Null[T any]() Optional[T] { return Optional[T]{kind: optionalNull} }

// IsSet 是否设置了值或 NULL。
func (o Optional[T]) IsSet() bool { return o.kind != optionalNone }

// IsNull 是否显式 NULL。
func (o Optional[T]) IsNull() bool { return o.kind == optionalNull }

// Get 读取设置值；未设置或 NULL 返回 false。
func (o Optional[T]) Get() (T, bool) {
	if o.kind != optionalSome {
		var zero T
		return zero, false
	}
	return o.value, true
}

// UnmarshalJSON 实现 PATCH DTO 的 JSON 三态：字段缺省时不调用（保持 None），
// null 解码为 Null，其他 JSON 值解码为 Some。解码失败时保持原状态不变。
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		var zero T
		o.kind = optionalNull
		o.value = zero
		return nil
	}
	var v T
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	o.kind = optionalSome
	o.value = v
	return nil
}

// UnmarshalText 实现表单/query 的 Optional 绑定：出现即视为 Some，按 JSON 值或字符串解码。
// 表单无法表达显式 NULL（PATCH JSON body 才可表达 Null）。
func (o *Optional[T]) UnmarshalText(text []byte) error {
	trimmed := bytes.TrimSpace(text)
	var v T
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &v); err == nil {
			o.kind = optionalSome
			o.value = v
			return nil
		}
	}
	quoted, qerr := json.Marshal(string(text))
	if qerr != nil {
		return qerr
	}
	if err := json.Unmarshal(quoted, &v); err != nil {
		return err
	}
	o.kind = optionalSome
	o.value = v
	return nil
}

type optionalAccessor interface {
	patchValue() (optionalKind, any)
}

func (o Optional[T]) patchValue() (optionalKind, any) {
	if o.kind != optionalSome {
		return o.kind, nil
	}
	return optionalSome, o.value
}

// Patch 是 UpdatePatch 使用的类型化更新结构包装。
type Patch[T any] struct {
	raw any
}

// PatchOf 从具体补丁结构体构造 Patch[T]（P 的字段应为 Optional[...]），保持调用处静态类型。
func PatchOf[T any, P any](p *P) *Patch[T] {
	return &Patch[T]{raw: p}
}

// FieldSet 是 UpdateFields 使用的字段掩码包装。
type FieldSet[T any] struct {
	raw any
}

// FieldsOf 从具体 bool 掩码结构体构造 FieldSet[T]；true 表示写入该字段。
func FieldsOf[T any, M any](m *M) *FieldSet[T] {
	return &FieldSet[T]{raw: m}
}

type writeEntry struct {
	col   string
	state optionalKind
	val   any
}

func structPointerValue(raw any, what string) (reflect.Value, error) {
	if raw == nil {
		return reflect.Value{}, errs.NewError("invalid_argument", "orm: "+what+" 不能为 nil")
	}
	v := reflect.ValueOf(raw)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return reflect.Value{}, errs.NewError("invalid_argument", "orm: "+what+" 必须为非 nil 结构体指针")
	}
	v = v.Elem()
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, errs.NewError("invalid_argument", "orm: "+what+" 必须指向结构体")
	}
	return v, nil
}

func fieldColumnName(sf reflect.StructField) string {
	col := sf.Tag.Get("db")
	if col == "-" {
		return ""
	}
	if col == "" {
		col = parseName(sf.Name)
	}
	return col
}

// validateMutableColumn 校验列存在且允许被 UPDATE 修改（禁止主键/软删除/时间戳/租户/版本列）。
func (r *Repository[T]) validateMutableColumn(col string) error {
	if _, ok := r.meta.colIndex[col]; !ok {
		return errs.NewError("invalid_argument", "orm: 未知列 "+col)
	}
	if col == r.meta.pkCol || col == r.meta.deleted {
		return errs.NewError("invalid_argument", "orm: 禁止更新主键/软删除列")
	}
	if col == r.meta.created || col == r.meta.updated {
		return errs.NewError("invalid_argument", "orm: 禁止更新自动维护时间戳列 "+col)
	}
	if r.tenantScoped() && col == r.tenantCol {
		return errs.NewError("invalid_argument", "orm: 禁止更新租户列 "+col)
	}
	if r.versionScoped() && col == r.versionCol {
		return errs.NewError("invalid_argument", "orm: 禁止更新版本列 "+col)
	}
	return nil
}

func (r *Repository[T]) parsePatchColumns(p *Patch[T]) ([]writeEntry, error) {
	if p == nil {
		return nil, errs.NewError("invalid_argument", "orm: Patch 不能为 nil")
	}
	v, err := structPointerValue(p.raw, "Patch")
	if err != nil {
		return nil, err
	}
	entries := make([]writeEntry, 0, v.NumField())
	seen := make(map[string]bool)
	if err := r.walkPatchFields(v, &entries, seen, 0); err != nil {
		return nil, err
	}
	return entries, nil
}

func (r *Repository[T]) walkPatchFields(v reflect.Value, out *[]writeEntry, seen map[string]bool, depth int) error {
	if depth > 2 {
		return errs.NewError("invalid_argument", "orm: Patch 嵌入结构体层级过深")
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && sf.Tag.Get("db") == "" {
			if err := r.walkPatchFields(fv, out, seen, depth+1); err != nil {
				return err
			}
			continue
		}
		col := fieldColumnName(sf)
		if col == "" {
			continue
		}
		if !validColumnIdent(col) {
			return errs.NewError("invalid_argument", fmt.Sprintf("orm: Patch 列名 %q 非法", col))
		}
		acc, ok := fv.Interface().(optionalAccessor)
		if !ok {
			return errs.NewError("invalid_argument", fmt.Sprintf("orm: Patch 字段 %s 必须为 orm.Optional[...]", sf.Name))
		}
		if idv := reflect.ValueOf(acc); idv.Kind() == reflect.Pointer && idv.IsNil() {
			return errs.NewError("invalid_argument", fmt.Sprintf("orm: Patch 字段 %s 不能为 nil 指针", sf.Name))
		}
		if seen[col] {
			return errs.NewError("invalid_argument", "orm: Patch 列名重复: "+col)
		}
		seen[col] = true
		state, val := acc.patchValue()
		if state == optionalNone {
			continue
		}
		if err := r.validateMutableColumn(col); err != nil {
			return err
		}
		if state == optionalSome {
			norm, nerr := r.normalizeColumnValue(col, val)
			if nerr != nil {
				return nerr
			}
			val = norm
		} else {
			val = nil
		}
		*out = append(*out, writeEntry{col: col, state: state, val: val})
	}
	return nil
}

func (r *Repository[T]) normalizeColumnValue(col string, val any) (any, error) {
	idx, ok := r.meta.colIndex[col]
	if !ok {
		return nil, errs.NewError("invalid_argument", "orm: 未知列 "+col)
	}
	var tmp T
	rv := deref(reflect.ValueOf(&tmp))
	f := fieldByIndex(rv, idx)
	if !f.IsValid() || !f.CanSet() {
		return nil, errs.NewError("internal_error", "orm: 列 "+col+" 字段不可写")
	}
	if err := setValue(f, val); err != nil {
		return nil, errs.Wrap(err, "invalid_argument", fmt.Sprintf("orm: 列 %q 值类型不符", col))
	}
	return f.Interface(), nil
}

func (r *Repository[T]) parseFieldSet(mask *FieldSet[T]) ([]string, error) {
	if mask == nil {
		return nil, errs.NewError("invalid_argument", "orm: FieldSet 不能为 nil")
	}
	v, err := structPointerValue(mask.raw, "FieldSet")
	if err != nil {
		return nil, err
	}
	cols := make([]string, 0, v.NumField())
	seen := make(map[string]bool)
	if err := r.walkMaskFields(v, &cols, seen, 0); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, errs.NewError("invalid_argument", "orm: UpdateFields 未选择任何字段")
	}
	sort.Strings(cols)
	return cols, nil
}

func (r *Repository[T]) walkMaskFields(v reflect.Value, out *[]string, seen map[string]bool, depth int) error {
	if depth > 2 {
		return errs.NewError("invalid_argument", "orm: FieldSet 嵌入结构体层级过深")
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		if sf.Anonymous && sf.Type.Kind() == reflect.Struct && sf.Tag.Get("db") == "" {
			if err := r.walkMaskFields(fv, out, seen, depth+1); err != nil {
				return err
			}
			continue
		}
		if fv.Kind() != reflect.Bool {
			return errs.NewError("invalid_argument", fmt.Sprintf("orm: FieldSet 字段 %s 必须为 bool", sf.Name))
		}
		col := fieldColumnName(sf)
		if col == "" {
			continue
		}
		if !validColumnIdent(col) {
			return errs.NewError("invalid_argument", fmt.Sprintf("orm: FieldSet 列名 %q 非法", col))
		}
		if !fv.Bool() {
			continue
		}
		if seen[col] {
			return errs.NewError("invalid_argument", "orm: FieldSet 列名重复: "+col)
		}
		seen[col] = true
		if err := r.validateMutableColumn(col); err != nil {
			return err
		}
		*out = append(*out, col)
	}
	return nil
}

func (r *Repository[T]) execEntriesUpdate(ctx context.Context, id any, entries []writeEntry, tid string, expected *int64, now time.Time) (int64, int64, error) {
	data := make(map[string]any, len(entries))
	for _, e := range entries {
		data[e.col] = e.val
	}
	cols, vals, err := r.validateWriteColumns(data)
	if err != nil {
		return 0, 0, err
	}
	affected, nv, err := r.execColumnUpdate(ctx, id, cols, vals, tid, expected, now)
	if err != nil {
		return 0, 0, err
	}
	if affected == 0 {
		return 0, 0, r.finishZeroRow(ctx, id, tid, expected)
	}
	return affected, nv, nil
}

// applyEntries 将补丁/字段值应用到模型并返回列基线（用于钩子变更收集）。
func (r *Repository[T]) applyEntries(rv reflect.Value, entries []writeEntry) (baseline map[string]any, orig map[string]any, err error) {
	baseline = make(map[string]any, len(entries))
	orig = make(map[string]any, len(entries))
	for _, e := range entries {
		idx, ok := r.meta.colIndex[e.col]
		if !ok {
			return nil, nil, errs.NewError("invalid_argument", "orm: 未知列 "+e.col)
		}
		f := fieldByIndex(rv, idx)
		if !f.IsValid() || !f.CanSet() {
			return nil, nil, errs.NewError("internal_error", "orm: 列 "+e.col+" 字段不可写")
		}
		f.Set(reflect.Zero(f.Type()))
		if e.state == optionalSome && e.val != nil {
			if err := setValue(f, e.val); err != nil {
				return nil, nil, errs.Wrap(err, "invalid_argument", fmt.Sprintf("orm: 列 %q 值类型不符", e.col))
			}
		}
		baseline[e.col] = f.Interface()
		orig[e.col] = e.val
	}
	return baseline, orig, nil
}

func (r *Repository[T]) collectEntries(m reflect.Value, entries []writeEntry, baseline, orig map[string]any) map[string]any {
	out := make(map[string]any, len(entries))
	for _, e := range entries {
		idx, ok := r.meta.colIndex[e.col]
		if !ok {
			out[e.col] = orig[e.col]
			continue
		}
		f := fieldByIndex(m, idx)
		if !f.IsValid() || !f.CanInterface() {
			out[e.col] = orig[e.col]
			continue
		}
		cur := f.Interface()
		if base, ok := baseline[e.col]; ok && reflect.DeepEqual(cur, base) {
			out[e.col] = orig[e.col]
		} else {
			out[e.col] = cur
		}
	}
	return out
}

// UpdatePatch 按类型化补丁更新指定字段（ADR-049）：Optional 未设置跳过、Null 写 SQL NULL。
func (r *Repository[T]) UpdatePatch(ctx context.Context, id any, p *Patch[T], opts ...WriteOption) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
	expected, oerr := resolveWriteOptions(r.versionScoped(), opts)
	if oerr != nil {
		return 0, oerr
	}
	entries, err := r.parsePatchColumns(p)
	if err != nil {
		return 0, err
	}
	if len(entries) == 0 {
		return 0, errs.NewError("invalid_argument", "orm: Patch 至少需要一个已设置字段")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].col < entries[j].col })
	now := time.Now().UTC()
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		return r.updateEntriesWithHooks(ctx, id, entries, tid, expected, now)
	}
	affected, _, err := r.execEntriesUpdate(ctx, id, entries, tid, expected, now)
	if err != nil {
		return 0, err
	}
	return affected, nil
}

func (r *Repository[T]) updateEntriesWithHooks(ctx context.Context, id any, entries []writeEntry, tid string, expected *int64, now time.Time) (int64, error) {
	m, err := r.Find(ctx, id)
	if err != nil {
		return 0, err
	}
	rv := deref(reflect.ValueOf(m))
	if expected != nil {
		cur, verr := r.versionAt(rv)
		if verr != nil {
			return 0, verr
		}
		if cur != *expected {
			return 0, r.versionConflictErr()
		}
	}
	baseline, orig, err := r.applyEntries(rv, entries)
	if err != nil {
		return 0, err
	}
	if r.hooks.has(hookBeforeUpdate) {
		if err := r.hooks.run(ctx, m, hookBeforeUpdate); err != nil {
			return 0, err
		}
	}
	if r.tenantScoped() {
		if err := r.verifyTenantValue(rv, tid); err != nil {
			return 0, err
		}
	}
	if expected != nil {
		if err := r.verifyVersionUnchanged(rv, *expected); err != nil {
			return 0, err
		}
	}
	eff := r.collectEntries(rv, entries, baseline, orig)
	affected, nv, err := r.execEntriesUpdate(ctx, id, entriesFromMap(r.meta, eff), tid, expected, now)
	if err != nil {
		return 0, err
	}
	if expected != nil {
		if err := r.setVersionAt(rv, nv); err != nil {
			return 0, err
		}
	}
	if r.meta.updated != "" {
		setTime(rv, r.meta.updatedI, now)
	}
	if r.hooks.has(hookAfterUpdate) {
		if err := r.hooks.run(ctx, m, hookAfterUpdate); err != nil {
			return affected, err
		}
	}
	return affected, nil
}

func entriesFromMap(m *metaData, data map[string]any) []writeEntry {
	cols, _ := sortedColumnValues(data)
	out := make([]writeEntry, 0, len(cols))
	for _, c := range cols {
		state := optionalSome
		if data[c] == nil {
			state = optionalNull
		}
		out = append(out, writeEntry{col: c, state: state, val: data[c]})
	}
	return out
}

// UpdateFields 按 bool 字段掩码从 model 提取值更新指定字段（ADR-049）。
func (r *Repository[T]) UpdateFields(ctx context.Context, id any, model *T, fields *FieldSet[T], opts ...WriteOption) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
	expected, oerr := resolveWriteOptions(r.versionScoped(), opts)
	if oerr != nil {
		return 0, oerr
	}
	if model == nil {
		return 0, errs.NewError("invalid_argument", "orm: UpdateFields model 不能为 nil")
	}
	cols, err := r.parseFieldSet(fields)
	if err != nil {
		return 0, err
	}
	rvModel := deref(reflect.ValueOf(model))
	if r.tenantScoped() {
		if err := r.bindTenantValue(rvModel, tid); err != nil {
			return 0, err
		}
	}
	entries := make([]writeEntry, 0, len(cols))
	for _, col := range cols {
		idx, ok := r.meta.colIndex[col]
		if !ok {
			return 0, errs.NewError("invalid_argument", "orm: 未知列 "+col)
		}
		f := fieldByIndex(rvModel, idx)
		if !f.IsValid() || !f.CanInterface() {
			return 0, errs.NewError("internal_error", "orm: 列 "+col+" 字段不可读取")
		}
		entries = append(entries, writeEntry{col: col, state: optionalSome, val: f.Interface()})
	}
	now := time.Now().UTC()
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		m, ferr := r.Find(ctx, id)
		if ferr != nil {
			return 0, ferr
		}
		rvM := deref(reflect.ValueOf(m))
		if expected != nil {
			cur, verr := r.versionAt(rvM)
			if verr != nil {
				return 0, verr
			}
			if cur != *expected {
				return 0, r.versionConflictErr()
			}
		}
		baseline, orig, aerr := r.applyEntries(rvM, entries)
		if aerr != nil {
			return 0, aerr
		}
		if r.hooks.has(hookBeforeUpdate) {
			if herr := r.hooks.run(ctx, m, hookBeforeUpdate); herr != nil {
				return 0, herr
			}
		}
		if r.tenantScoped() {
			if terr := r.verifyTenantValue(rvM, tid); terr != nil {
				return 0, terr
			}
		}
		if expected != nil {
			if verr := r.verifyVersionUnchanged(rvM, *expected); verr != nil {
				return 0, verr
			}
		}
		eff := r.collectEntries(rvM, entries, baseline, orig)
		affected, nv, uerr := r.execEntriesUpdate(ctx, id, entriesFromMap(r.meta, eff), tid, expected, now)
		if uerr != nil {
			return 0, uerr
		}
		if expected != nil {
			if err := r.setVersionAt(rvM, nv); err != nil {
				return 0, err
			}
		}
		if r.meta.updated != "" {
			setTime(rvM, r.meta.updatedI, now)
		}
		if r.hooks.has(hookAfterUpdate) {
			if herr := r.hooks.run(ctx, m, hookAfterUpdate); herr != nil {
				return affected, herr
			}
		}
		return affected, nil
	}
	affected, nv, uerr := r.execColumnUpdate(ctx, id, entriesCols(entries), entriesVals(entries), tid, expected, now)
	if uerr != nil {
		return 0, uerr
	}
	if affected == 0 {
		return 0, r.finishZeroRow(ctx, id, tid, expected)
	}
	if expected != nil {
		if err := r.setVersionAt(rvModel, nv); err != nil {
			return 0, err
		}
	}
	if r.meta.updated != "" {
		setTime(rvModel, r.meta.updatedI, now)
	}
	return affected, nil
}

func entriesCols(entries []writeEntry) []string {
	cols := make([]string, len(entries))
	for i, e := range entries {
		cols[i] = e.col
	}
	return cols
}

func entriesVals(entries []writeEntry) []any {
	vals := make([]any, len(entries))
	for i, e := range entries {
		vals[i] = e.val
	}
	return vals
}

// UpdateChanged 基于显式 before/after 快照仅更新发生变化的列（ADR-049）。
func (r *Repository[T]) UpdateChanged(ctx context.Context, id any, before, after *T, opts ...WriteOption) (int64, error) {
	database.CheckGuard(ctx, r.exec)
	tid, terr := r.requireTenant(ctx)
	if terr != nil {
		return 0, terr
	}
	expected, oerr := resolveWriteOptions(r.versionScoped(), opts)
	if oerr != nil {
		return 0, oerr
	}
	if before == nil || after == nil {
		return 0, errs.NewError("invalid_argument", "orm: UpdateChanged before/after 不能为 nil")
	}
	rvBefore := deref(reflect.ValueOf(before))
	rvAfter := deref(reflect.ValueOf(after))
	pkB := fieldByIndex(rvBefore, r.meta.pkIndex)
	pkA := fieldByIndex(rvAfter, r.meta.pkIndex)
	if !pkB.IsValid() || !pkA.IsValid() {
		return 0, errs.NewError("invalid_argument", "orm: UpdateChanged 模型缺少主键")
	}
	var pkNonZero bool
	if r.meta.uuidPK {
		pkNonZero = pkA.String() != "" && pkA.String() == pkB.String()
	} else {
		nA, okA := fieldInt64Value(pkA)
		nB, okB := fieldInt64Value(pkB)
		pkNonZero = okA && okB && nA != 0 && nA == nB
	}
	if !pkNonZero {
		return 0, errs.NewError("invalid_argument", "orm: UpdateChanged before/after 主键必须相等且非零")
	}
	if !pkMatchesID(id, pkA, r.meta.uuidPK) {
		return 0, errs.NewError("invalid_argument", "orm: UpdateChanged id 与模型主键不一致")
	}
	if r.tenantScoped() {
		if err := r.bindTenantValue(rvAfter, tid); err != nil {
			return 0, err
		}
		bf := fieldByIndex(rvBefore, r.tenantIdx)
		if bf.IsValid() && bf.Kind() == reflect.String && bf.String() != "" && bf.String() != tid {
			return 0, tenantMismatchErr(r.tenantCol)
		}
	}
	if r.versionScoped() {
		vb, err := r.versionAt(rvBefore)
		if err != nil {
			return 0, err
		}
		va, err := r.versionAt(rvAfter)
		if err != nil {
			return 0, err
		}
		if vb != va {
			return 0, errs.NewError("invalid_argument", "orm: UpdateChanged 不得直接修改版本列 "+r.versionCol+"，请使用 ExpectVersion")
		}
	}
	changed, err := r.diffModels(rvBefore, rvAfter)
	if err != nil {
		return 0, err
	}
	if len(changed) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	if r.hooks.has(hookBeforeUpdate) || r.hooks.has(hookAfterUpdate) {
		origVersion := int64(0)
		if r.versionScoped() {
			origVersion, _ = r.versionAt(rvAfter)
		}
		if r.hooks.has(hookBeforeUpdate) {
			if err := r.hooks.run(ctx, after, hookBeforeUpdate); err != nil {
				return 0, err
			}
		}
		if r.tenantScoped() {
			if err := r.verifyTenantValue(rvAfter, tid); err != nil {
				return 0, err
			}
		}
		if r.versionScoped() {
			cur, verr := r.versionAt(rvAfter)
			if verr != nil {
				return 0, verr
			}
			if cur != origVersion {
				return 0, errs.NewError("invalid_argument", "orm: 钩子禁止修改版本列 "+r.versionCol)
			}
		}
		changed, err = r.diffModels(rvBefore, rvAfter)
		if err != nil {
			return 0, err
		}
		if len(changed) == 0 {
			return 0, nil
		}
	}
	cols, vals, err := r.validateWriteColumns(changed)
	if err != nil {
		return 0, err
	}
	affected, nv, err := r.execColumnUpdate(ctx, id, cols, vals, tid, expected, now)
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		return 0, r.finishZeroRow(ctx, id, tid, expected)
	}
	if expected != nil {
		if err := r.setVersionAt(rvAfter, nv); err != nil {
			return 0, err
		}
	}
	if r.meta.updated != "" {
		setTime(rvAfter, r.meta.updatedI, now)
	}
	if r.hooks.has(hookAfterUpdate) {
		if err := r.hooks.run(ctx, after, hookAfterUpdate); err != nil {
			return affected, err
		}
	}
	return affected, nil
}

func (r *Repository[T]) diffModels(before, after reflect.Value) (map[string]any, error) {
	out := make(map[string]any)
	for _, col := range r.meta.cols {
		if col == r.meta.created || col == r.meta.updated || (r.tenantScoped() && col == r.tenantCol) || (r.versionScoped() && col == r.versionCol) {
			continue
		}
		idx, ok := r.meta.colIndex[col]
		if !ok {
			continue
		}
		bf := fieldByIndex(before, idx)
		af := fieldByIndex(after, idx)
		if !bf.IsValid() || !af.IsValid() || !bf.CanInterface() || !af.CanInterface() {
			return nil, errs.NewError("internal_error", "orm: 列 "+col+" 字段不可读取")
		}
		if !reflect.DeepEqual(bf.Interface(), af.Interface()) {
			out[col] = af.Interface()
		}
	}
	return out, nil
}

func pkMatchesID(id any, pk reflect.Value, uuid bool) bool {
	if uuid {
		s, ok := id.(string)
		return ok && s == pk.String()
	}
	n, ok := toInt64(id)
	if !ok {
		return false
	}
	pn, pok := fieldInt64Value(pk)
	return pok && n == pn
}
