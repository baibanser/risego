package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/baibanser/risego/errs"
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
			return nil, err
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
				return nil, fmt.Errorf("database: 列 %q 扫描失败: %w", cols[cp.col], err)
			}
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
		return nil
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

const scanMaxInt64Uint64 uint64 = 1<<63 - 1

func setScanValue(fv reflect.Value, v any) error {
	if v == nil {
		switch fv.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			fv.Set(reflect.Zero(fv.Type()))
		}
		return nil
	}
	if !fv.CanSet() {
		return fmt.Errorf("字段不可设置")
	}
	if valuer, ok := v.(driver.Valuer); ok {
		converted, err := valuer.Value()
		if err != nil {
			return fmt.Errorf("driver.Valuer 取值失败: %w", err)
		}
		if converted == nil {
			return setScanValue(fv, nil)
		}
		return setScanValue(fv, converted)
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := setScanValue(elem.Elem(), v); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	sv := reflect.ValueOf(v)
	if sv.Type().AssignableTo(fv.Type()) {
		fv.Set(sv)
		return nil
	}
	if sc, ok := fv.Addr().Interface().(sql.Scanner); ok {
		if err := sc.Scan(v); err != nil {
			return fmt.Errorf("Scanner 装载失败: %w", err)
		}
		return nil
	}
	switch fv.Kind() {
	case reflect.String:
		switch x := v.(type) {
		case string:
			fv.SetString(x)
			return nil
		case []byte:
			fv.SetString(string(x))
			return nil
		case [16]byte:
			fv.SetString(fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16]))
			return nil
		}
	case reflect.Bool:
		if x, ok := v.(bool); ok {
			fv.SetBool(x)
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n, ok := scanToInt64(v); ok && !fv.OverflowInt(n) {
			fv.SetInt(n)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if u, ok := scanToUint64(v); ok && !fv.OverflowUint(u) {
			fv.SetUint(u)
			return nil
		}
	case reflect.Float32, reflect.Float64:
		switch x := v.(type) {
		case float64:
			fv.SetFloat(x)
			return nil
		case float32:
			fv.SetFloat(float64(x))
			return nil
		}
	case reflect.Struct:
		if sv.Type().ConvertibleTo(fv.Type()) {
			fv.Set(sv.Convert(fv.Type()))
			return nil
		}
	case reflect.Slice:
		if fv.Type().Elem().Kind() == reflect.Uint8 {
			switch x := v.(type) {
			case []byte:
				fv.SetBytes(x)
				return nil
			case string:
				fv.SetBytes([]byte(x))
				return nil
			}
		}
	case reflect.Interface:
		if fv.NumMethod() == 0 {
			fv.Set(sv)
			return nil
		}
	}
	return fmt.Errorf("无法从 %T 映射到 %s", v, fv.Type())
}

func scanToInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		if uint64(x) > scanMaxInt64Uint64 {
			return 0, false
		}
		return int64(x), true
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		if x > scanMaxInt64Uint64 {
			return 0, false
		}
		return int64(x), true
	}
	return 0, false
}

func scanToUint64(v any) (uint64, bool) {
	switch x := v.(type) {
	case int:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case int8:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case int16:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case int32:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case int64:
		if x < 0 {
			return 0, false
		}
		return uint64(x), true
	case uint:
		return uint64(x), true
	case uint8:
		return uint64(x), true
	case uint16:
		return uint64(x), true
	case uint32:
		return uint64(x), true
	case uint64:
		return x, true
	}
	return 0, false
}
