package orm

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// LoadBelongsTo 反向关联（多对一）：parents 各持外键 parentFKField（如 "UserID"），
// 批量查 related 表 WHERE relatedKey IN (fk 值集合)，按外键一对一映射。
// 缺失关联的键不出现在返回 map。
func LoadBelongsTo[P, C any](ctx context.Context, related *Repository[C], parents []P, parentFKField, relatedKey string) (map[int64]*C, error) {
	many, err := LoadHasMany[P, C](ctx, related, parents, parentFKField, relatedKey)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]*C, len(many))
	for k, list := range many {
		if len(list) > 0 {
			c := list[0]
			out[k] = &c
		}
	}
	return out, nil
}

// LoadHasOne 一对一关联（父持子外键，同 BelongsTo 查询形态，取首条）。
func LoadHasOne[P, C any](ctx context.Context, related *Repository[C], parents []P, parentFKField, relatedKey string) (map[int64]*C, error) {
	return LoadBelongsTo[P, C](ctx, related, parents, parentFKField, relatedKey)
}

// LoadHasMany 显式 HasMany 二次查询辅助（文档 04 §5.6，v1 仅此一种关联）：
// 取出 parents 的 parentField（如 "ID"）键值，批量查询 child 表
// WHERE childFK IN (keys)，按外键分组返回。
// 挂接由调用方显式完成——避免隐式赋值魔法（D06）。
// child 查询遵循 childRepo 的软删除过滤；键分块 500。
func LoadHasMany[P, C any](ctx context.Context, childRepo *Repository[C], parents []P, parentField, childFK string) (map[int64][]C, error) {
	if childRepo == nil || childRepo.meta == nil {
		return nil, errs.NewError("invalid_argument", "orm: LoadHasMany 子仓储不能为 nil")
	}
	fkIdx := fieldIndexOfCol(childRepo.meta, childFK)
	if fkIdx == nil {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 子模型缺少外键列 %q 的字段映射", childFK))
	}
	if len(parents) == 0 {
		return map[int64][]C{}, nil
	}
	parentIdx, pErr := parentKeyIndex[P](parentField, "LoadHasMany 父")
	if pErr != nil {
		return nil, pErr
	}
	keys := make([]int64, 0, len(parents))
	seen := make(map[int64]bool, len(parents))
	for i := range parents {
		pv := deref(reflect.ValueOf(&parents[i]))
		k, err := keyAt[int64](fieldByIndex(pv, parentIdx), parentField, "LoadHasMany 父")
		if err != nil {
			return nil, err
		}
		if k == 0 {
			continue
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	out := make(map[int64][]C, len(keys))
	for start := 0; start < len(keys); start += 500 {
		end := min(start+500, len(keys))
		children, err := childRepo.queryNoAuto(ctx).NoLimit().WhereIn(childFK, toAny(keys[start:end])...).Get(ctx)
		if err != nil {
			return nil, err
		}
		for j := range children {
			cv := deref(reflect.ValueOf(&children[j]))
			fk, err := keyAt[int64](fieldByIndex(cv, fkIdx), childFK, "子模型外键")
			if err != nil {
				return nil, err
			}
			out[fk] = append(out[fk], children[j])
		}
	}
	return out, nil
}

func toAny(xs []int64) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func fieldIndexOfCol(m *metaData, col string) []int {
	return m.colIndex[col]
}

// parentKeyIndex 预解析父模型键字段索引（P-13：每次加载只解析一次，避免逐父行 FieldByName）。
// 仅在 len(parents)>0 时调用，保持空父集不校验父字段的既有契约。
func parentKeyIndex[P any](parentField, role string) ([]int, error) {
	t := reflect.TypeOf((*P)(nil)).Elem()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 字段 %q 不存在或未导出", role, parentField))
	}
	f, ok := t.FieldByName(parentField)
	if !ok || !f.IsExported() {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 字段 %q 不存在或未导出", role, parentField))
	}
	return f.Index, nil
}

func keyAt[K comparable](f reflect.Value, name, role string) (K, error) {
	var zero K
	if !f.IsValid() {
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 字段 %q 无法取值", role, name))
	}
	kt := reflect.TypeOf((*K)(nil)).Elem()
	out := reflect.New(kt).Elem()
	switch kt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if !isIntKind(f.Kind()) {
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 字段 %q 类型应为整数（实际 %s）", role, name, f.Type()))
		}
		n, ok := fieldInt64Value(f)
		if !ok {
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 字段 %q 值溢出目标键类型 %s", role, name, kt))
		}
		if out.OverflowInt(n) {
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 字段 %q 值溢出目标键类型 %s", role, name, kt))
		}
		out.SetInt(n)
	case reflect.String:
		if f.Kind() != reflect.String {
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 字段 %q 类型应为 string（实际 %s）", role, name, f.Type()))
		}
		out.SetString(f.String())
	default:
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 字段 %q 的键类型 %s 不受支持", role, name, kt))
	}
	return out.Interface().(K), nil
}

// ---- string 键变体（ADR-011 遗留补全，v1.2.0：UUID 关联加载） ----
// 复用同一泛化内核（键类型 K comparable，键提取经反射 Kind 分支）。

// LoadHasManyStr HasMany 的 string 键变体（UUID 主键关联）。
func LoadHasManyStr[P, C any](ctx context.Context, childRepo *Repository[C], parents []P, parentField, childFK string) (map[string][]C, error) {
	return loadMany[P, C, string](ctx, childRepo, parents, parentField, childFK)
}

// LoadBelongsToStr 反向关联 string 键变体。
func LoadBelongsToStr[P, C any](ctx context.Context, related *Repository[C], parents []P, parentFKField, relatedKey string) (map[string]*C, error) {
	many, err := LoadHasManyStr[P, C](ctx, related, parents, parentFKField, relatedKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*C, len(many))
	for k, list := range many {
		if len(list) > 0 {
			c := list[0]
			out[k] = &c
		}
	}
	return out, nil
}

// LoadHasOneStr 一对一关联 string 键变体（同 BelongsTo 查询形态，取首条）。
func LoadHasOneStr[P, C any](ctx context.Context, related *Repository[C], parents []P, parentFKField, relatedKey string) (map[string]*C, error) {
	return LoadBelongsToStr[P, C](ctx, related, parents, parentFKField, relatedKey)
}

// loadMany 泛化内核：键类型 K comparable，按反射 Kind 安全取键。
func loadMany[P any, C any, K comparable](ctx context.Context, childRepo *Repository[C], parents []P, parentField, childFK string) (map[K][]C, error) {
	if childRepo == nil || childRepo.meta == nil {
		return nil, errs.NewError("invalid_argument", "orm: 关联加载子仓储不能为 nil")
	}
	fkIdx := fieldIndexOfCol(childRepo.meta, childFK)
	if fkIdx == nil {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 子模型缺少外键列 %q 的字段映射", childFK))
	}
	if len(parents) == 0 {
		return map[K][]C{}, nil
	}
	parentIdx, pErr := parentKeyIndex[P](parentField, "关联加载父")
	if pErr != nil {
		return nil, pErr
	}
	keys := make([]K, 0, len(parents))
	seen := make(map[K]bool, len(parents))
	for i := range parents {
		pv := deref(reflect.ValueOf(&parents[i]))
		k, kerr := keyAt[K](fieldByIndex(pv, parentIdx), parentField, "关联加载父")
		if kerr != nil {
			return nil, kerr
		}
		var zero K
		// 跳过零值键（未关联）
		if any(k) == any(zero) {
			continue
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	out := make(map[K][]C, len(keys))
	for start := 0; start < len(keys); start += 500 {
		end := min(start+500, len(keys))
		chunk := make([]any, 0, end-start)
		for _, k := range keys[start:end] {
			chunk = append(chunk, k)
		}
		children, err := childRepo.queryNoAuto(ctx).NoLimit().WhereIn(childFK, chunk...).Get(ctx)
		if err != nil {
			return nil, err
		}
		for j := range children {
			cv := deref(reflect.ValueOf(&children[j]))
			fk, kerr := keyAt[K](fieldByIndex(cv, fkIdx), childFK, "子模型外键")
			if kerr != nil {
				return nil, kerr
			}
			out[fk] = append(out[fk], children[j])
		}
	}
	return out, nil
}

// m2mJoinScope 多对多中间表显式租户过滤（ADR-059）。
type m2mJoinScope struct {
	tenantCol string
	tenantID  string
}

// LoadManyToMany 批量加载多对多关联（v1.7.15）：
// parents 经 parentField 取父键 → 查中间表 joinTable(joinParentCol, joinChildCol) →
// 批量查 childRepo 主键 = joinChildCol 值的子行 → 按父键分组返回。
// 键均为 int64（string/UUID 键用 LoadManyToManyStr）；子行查询遵循 childRepo 软删除过滤。
// 直接调用本函数不包含中间表租户过滤；父仓储启用租户时应通过 WithManyToMany +
// WithJoinTenantColumn 声明式关系加载（ADR-059）。
func LoadManyToMany[P, C any](ctx context.Context, childRepo *Repository[C], parents []P,
	joinTable, joinParentCol, joinChildCol, parentField string) (map[int64][]C, error) {
	return loadManyToMany[P, C, int64](ctx, childRepo, parents, joinTable, joinParentCol, joinChildCol, parentField, nil)
}

// LoadManyToManyStr 多对多关联的 string（UUID）键变体。
func LoadManyToManyStr[P, C any](ctx context.Context, childRepo *Repository[C], parents []P,
	joinTable, joinParentCol, joinChildCol, parentField string) (map[string][]C, error) {
	return loadManyToMany[P, C, string](ctx, childRepo, parents, joinTable, joinParentCol, joinChildCol, parentField, nil)
}

func loadManyToMany[P, C any, K comparable](ctx context.Context, childRepo *Repository[C], parents []P,
	joinTable, joinParentCol, joinChildCol, parentField string, joinScope *m2mJoinScope) (map[K][]C, error) {
	out := make(map[K][]C)
	if childRepo == nil || childRepo.meta == nil {
		return nil, errs.NewError("invalid_argument", "orm: 多对多子仓储不能为 nil")
	}
	if len(parents) == 0 {
		return out, nil
	}
	if childRepo.tenantScoped() {
		if _, err := childRepo.requireTenant(ctx); err != nil {
			return nil, err
		}
	}
	var qJoinTenant string
	if joinScope != nil {
		if joinScope.tenantCol == "" || joinScope.tenantID == "" {
			return nil, errs.NewError("invalid_argument", "orm: 多对多中间表租户作用域不完整")
		}
		q, err := database.QuoteIdent(joinScope.tenantCol)
		if err != nil {
			return nil, errs.NewError("invalid_argument", fmt.Sprintf("orm: 多对多中间表租户列 %q 非法: %v", joinScope.tenantCol, err))
		}
		qJoinTenant = q
	}
	parentIdx, pErr := parentKeyIndex[P](parentField, "多对多父")
	if pErr != nil {
		return nil, pErr
	}
	quote := func(role, name string) (string, error) {
		q, err := database.QuoteIdent(name)
		if err != nil {
			return "", errs.NewError("invalid_argument", fmt.Sprintf("orm: 多对多%s %q 非法: %v", role, name, err))
		}
		return q, nil
	}
	qTable, err := quote("中间表", joinTable)
	if err != nil {
		return nil, err
	}
	qParent, err := quote("父列", joinParentCol)
	if err != nil {
		return nil, err
	}
	qChild, err := quote("子列", joinChildCol)
	if err != nil {
		return nil, err
	}
	keys := make([]K, 0, len(parents))
	seen := make(map[K]bool, len(parents))
	for i := range parents {
		pv := deref(reflect.ValueOf(&parents[i]))
		k, kerr := keyAt[K](fieldByIndex(pv, parentIdx), parentField, "多对多父")
		if kerr != nil {
			return nil, kerr
		}
		var zero K
		if any(k) == any(zero) {
			continue
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return out, nil
	}

	links := make(map[K][]K)
	var childKeys []K
	childSeen := make(map[K]bool)
	for start := 0; start < len(keys); start += 500 {
		end := min(start+500, len(keys))
		ph := make([]string, 0, end-start)
		args := make([]any, 0, end-start+1)
		for i, k := range keys[start:end] {
			ph = append(ph, "$"+itoa(i+1))
			args = append(args, k)
		}
		where := qParent + " IN (" + strings.Join(ph, ", ") + ")"
		if qJoinTenant != "" {
			where += " AND " + qJoinTenant + " = $" + itoa(len(args)+1)
			args = append(args, joinScope.tenantID)
		}
		sqlStr := "SELECT " + qParent + " AS __p, " + qChild + " AS __c FROM " + qTable + " WHERE " + where
		rows, qerr := childRepo.queryRows(ctx, sqlStr, args...)
		if qerr != nil {
			return nil, wrapDB(qerr)
		}
		scanErr := func() error {
			defer rows.Close()
			for rows.Next() {
				vals, verr := rows.Values()
				if verr != nil {
					return wrapDB(verr)
				}
				if len(vals) < 2 {
					return errs.NewError("internal_error", "orm: 多对多中间表查询列数不足")
				}
				pk, perr := anyToKey[K](vals[0])
				if perr != nil {
					return perr
				}
				ck, cerr := anyToKey[K](vals[1])
				if cerr != nil {
					return cerr
				}
				links[pk] = append(links[pk], ck)
				if !childSeen[ck] {
					childSeen[ck] = true
					childKeys = append(childKeys, ck)
				}
			}
			if rerr := rows.Err(); rerr != nil {
				return wrapDB(rerr)
			}
			return nil
		}()
		if scanErr != nil {
			return nil, scanErr
		}
	}
	if len(childKeys) == 0 {
		return out, nil
	}

	childByKey := make(map[K]C, len(childKeys))
	for start := 0; start < len(childKeys); start += 500 {
		end := min(start+500, len(childKeys))
		vals := make([]any, 0, end-start)
		for _, k := range childKeys[start:end] {
			vals = append(vals, k)
		}
		children, cerr := childRepo.queryNoAuto(ctx).NoLimit().WhereIn(childRepo.meta.pkCol, vals...).Get(ctx)
		if cerr != nil {
			return nil, cerr
		}
		for i := range children {
			cv := deref(reflect.ValueOf(&children[i]))
			f := fieldByIndex(cv, childRepo.meta.pkIndex)
			ck, kerr := keyAt[K](f, childRepo.meta.pkCol, "多对多子主键")
			if kerr != nil {
				return nil, kerr
			}
			childByKey[ck] = children[i]
		}
	}

	for pk, cks := range links {
		added := make(map[K]bool, len(cks))
		for _, ck := range cks {
			if added[ck] {
				continue
			}
			added[ck] = true
			if child, ok := childByKey[ck]; ok {
				out[pk] = append(out[pk], child)
			}
		}
	}
	return out, nil
}

// anyToKey 将驱动值归一化为键类型 K（整数或 string/UUID）。
func anyToKey[K comparable](v any) (K, error) {
	var zero K
	if v == nil {
		return zero, errs.NewError("invalid_argument", "orm: 多对多键值为 NULL")
	}
	kt := reflect.TypeOf((*K)(nil)).Elem()
	out := reflect.New(kt).Elem()
	switch kt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch n := v.(type) {
		case int64:
			out.SetInt(n)
		case int32:
			out.SetInt(int64(n))
		case int:
			out.SetInt(int64(n))
		default:
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: 多对多整数键类型不支持驱动值 %T", v))
		}
	case reflect.String:
		switch s := v.(type) {
		case string:
			out.SetString(s)
		case []byte:
			out.SetString(string(s))
		case [16]byte:
			out.SetString(fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16]))
		default:
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: 多对多字符串键类型不支持驱动值 %T", v))
		}
	default:
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: 多对多键类型 %s 不受支持", kt))
	}
	return out.Interface().(K), nil
}

const maxRelationKeyUint64 = uint64(1<<63 - 1)

// fieldInt64Value 安全读取有符号/无符号整数字段（无符号超 MaxInt64 返回 false，不 panic）。
func fieldInt64Value(f reflect.Value) (int64, bool) {
	switch f.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return f.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := f.Uint()
		if u > maxRelationKeyUint64 {
			return 0, false
		}
		return int64(u), true
	}
	return 0, false
}
