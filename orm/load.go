package orm

import (
	"context"
	"fmt"
	"reflect"

	"github.com/baibanser/risego/errs"
)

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
