package orm

import (
	"context"
	"fmt"
	"reflect"

	"github.com/baibanser/risego/errs"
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
	if len(parents) == 0 {
		return map[int64][]C{}, nil
	}
	keys := make([]int64, 0, len(parents))
	seen := make(map[int64]bool, len(parents))
	for i := range parents {
		pv := deref(reflect.ValueOf(&parents[i]))
		k, err := keyField[int64](pv, parentField, "LoadHasMany 父")
		if err != nil {
			return nil, err
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	out := make(map[int64][]C, len(keys))
	for start := 0; start < len(keys); start += 500 {
		end := min(start+500, len(keys))
		children, err := childRepo.Query(ctx).NoLimit().WhereIn(childFK, toAny(keys[start:end])...).Get(ctx)
		if err != nil {
			return nil, err
		}
		for j := range children {
			cv := deref(reflect.ValueOf(&children[j]))
			fkIdx := fieldIndexOfCol(childRepo.meta, childFK)
			if fkIdx == nil {
				return nil, errs.NewError("invalid_argument",
					fmt.Sprintf("orm: 子模型缺少外键列 %q 的字段映射", childFK))
			}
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

func fieldIndexByName(v reflect.Value, name string) []int {
	t := v.Type()
	if f, ok := t.FieldByName(name); ok && f.IsExported() {
		return f.Index
	}
	return nil
}

func fieldIndexOfCol(m *metaData, col string) []int {
	return m.colIndex[col]
}

// keyField 安全读取父/关联字段并转换为目标键类型 K（P2-03）：字段缺失、
// 未导出或类型不匹配返回 invalid_argument，不 panic。
func keyField[K comparable](pv reflect.Value, name, role string) (K, error) {
	var zero K
	idx := fieldIndexByName(pv, name)
	if len(idx) == 0 {
		return zero, errs.NewError("invalid_argument",
			fmt.Sprintf("orm: %s 字段 %q 不存在或未导出", role, name))
	}
	return keyAt[K](fieldByIndex(pv, idx), name, role)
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
		if out.OverflowInt(f.Int()) {
			return zero, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: %s 字段 %q 值溢出目标键类型 %s", role, name, kt))
		}
		out.SetInt(f.Int())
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
	return loadMany[P, C, string](ctx, childRepo, parents, parentField, childFK,
		func(v reflect.Value) string { return v.String() })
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

// loadMany 泛化内核：键类型 K comparable，extract 按反射 Kind 取键。
func loadMany[P any, C any, K comparable](ctx context.Context, childRepo *Repository[C], parents []P, parentField, childFK string, extract func(reflect.Value) K) (map[K][]C, error) {
	if len(parents) == 0 {
		return map[K][]C{}, nil
	}
	keys := make([]K, 0, len(parents))
	seen := make(map[K]bool, len(parents))
	for i := range parents {
		pv := deref(reflect.ValueOf(&parents[i]))
		k, kerr := keyField[K](pv, parentField, "关联加载父")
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
		children, err := childRepo.Query(ctx).NoLimit().WhereIn(childFK, chunk...).Get(ctx)
		if err != nil {
			return nil, err
		}
		fkIdx := fieldIndexOfCol(childRepo.meta, childFK)
		if fkIdx == nil {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: 子模型缺少外键列 %q 的字段映射", childFK))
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
