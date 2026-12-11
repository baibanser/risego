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
		f := fieldByIndex(pv, fieldIndexByName(pv, parentField))
		if !f.IsValid() {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("orm: LoadHasMany 父字段 %q 不存在", parentField))
		}
		k := f.Int()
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
			fk := fieldByIndex(cv, fkIdx).Int()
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
