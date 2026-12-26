package database

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/fieldmap"
)

var scanPlans sync.Map // reflect.Type → map[column][]int

// Scan 将查询行集映射为结构体切片 T（R-13）：字段按 `db` 标签或
// snake_case 字段名匹配列（嵌入结构体展平），支持常见标量、time.Time、
// sql.Scanner 与 driver.Valuer 值；未知列忽略。不关闭 rows（由调用方负责）。
func Scan[T any](rows Rows) ([]T, error) {
	if rows == nil {
		return nil, errs.NewError("internal_error", "database: Scan 行集为空")
	}
	t := reflect.TypeOf(*new(T))
	plan, err := scanPlanOf(t)
	if err != nil {
		return nil, err
	}
	cols := rows.Columns()
	type colIdx struct {
		col int
		idx []int
	}
	colPlans := make([]colIdx, 0, len(cols))
	for i, c := range cols {
		if idx, ok := plan[c]; ok {
			colPlans = append(colPlans, colIdx{col: i, idx: idx})
		}
	}
	out := make([]T, 0, 8)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, wrapDB(err)
		}
		if len(vals) != len(cols) {
			return nil, errs.NewError("internal_error",
				fmt.Sprintf("database: Scan 列数(%d)与值数(%d)不一致", len(cols), len(vals)))
		}
		var item T
		rv := reflect.ValueOf(&item).Elem()
		for _, cp := range colPlans {
			fv := scanFieldByIndex(rv, cp.idx)
			if err := setScanValue(fv, vals[cp.col]); err != nil {
				return nil, errs.Wrap(err, "internal_error", fmt.Sprintf("database: 列 %q 扫描失败", cols[cp.col]))
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapDB(err)
	}
	return out, nil
}

// QueryAs 执行原生 SQL 并把结果映射为结构体切片 T（R-13）。
// 与 DB.Query/QueryRaw 相比提供类型化结果；内部关闭行集。
func QueryAs[T any](ctx context.Context, exec Executor, query string, args ...any) ([]T, error) {
	if exec == nil {
		return nil, errs.NewError("invalid_argument", "database: QueryAs 需要非 nil Executor")
	}
	rows, err := exec.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errs.NewError("internal_error", "database: QueryAs 行集为空")
	}
	defer rows.Close()
	return Scan[T](rows)
}

func scanPlanOf(t reflect.Type) (map[string][]int, error) {
	if v, ok := scanPlans.Load(t); ok {
		return v.(map[string][]int), nil
	}
	if t.Kind() != reflect.Struct {
		return nil, errs.NewError("internal_error", fmt.Sprintf("database: Scan 目标 %s 必须为结构体", t))
	}
	m := map[string][]int{}
	if err := walkScanStruct(t, nil, 0, m); err != nil {
		return nil, err
	}
	scanPlans.Store(t, m)
	return m, nil
}

func walkScanStruct(t reflect.Type, prefix []int, depth int, out map[string][]int) error {
	if depth > 2 {
		return errs.NewError("invalid_argument", "database: Scan 结构体嵌入层级过深（最多 2 层）")
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		idx := append(append([]int(nil), prefix...), i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct && f.Tag.Get("db") == "" {
			if err := walkScanStruct(f.Type, idx, depth+1, out); err != nil {
				return err
			}
			continue
		}
		col := f.Tag.Get("db")
		if col == "" {
			col = scanSnakeCase(f.Name)
		}
		if col == "-" {
			continue
		}
		if _, dup := out[col]; dup {
			return errs.NewError("internal_error", fmt.Sprintf("database: Scan 结构体列 %q 重复", col))
		}
		out[col] = idx
	}
	return nil
}

func scanSnakeCase(name string) string {
	var sb strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb.WriteByte('_')
			}
			sb.WriteRune(r + ('a' - 'A'))
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func scanFieldByIndex(v reflect.Value, idx []int) reflect.Value {
	for _, i := range idx {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v
}

func setScanValue(fv reflect.Value, v any) error {
	err := fieldmap.SetValue(fv, v, fieldmap.Options{
		AllowFloat:           true,
		AllowEmptyInterface:  true,
		Assignable:           true,
		ValuerBeforeSameType: true,
	})
	if err == nil {
		return nil
	}
	var oe *fieldmap.OpError
	if errors.As(err, &oe) {
		switch oe.Kind {
		case fieldmap.KindNotSettable:
			return fmt.Errorf("字段不可设置")
		case fieldmap.KindValuer:
			return fmt.Errorf("driver.Valuer 取值失败: %w", oe.Err)
		case fieldmap.KindScanner:
			return fmt.Errorf("scanner 装载失败: %w", oe.Err)
		}
	}
	return fmt.Errorf("无法从 %T 映射到 %s", v, fv.Type())
}

func scanToInt64(v any) (int64, bool) {
	return fieldmap.ToInt64(v)
}

func scanToUint64(v any) (uint64, bool) {
	return fieldmap.ToUint64(v)
}
