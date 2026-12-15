package orm

import (
	"database/sql"
	"fmt"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5/pgtype"
	"reflect"
	"strings"
	"time"
)

// ---- 映射（元数据缓存后零反射路径的唯一剩余反射为字段定位，均为索引直取） ----

func mapRows[T any](rows database.Rows, m *metaData) ([]T, error) {
	if rows == nil {
		return nil, errs.NewError("internal_error", "orm: 行集为空")
	}
	out := make([]T, 0, 8)
	cols := rows.Columns()
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		var t T
		rv := deref(reflect.ValueOf(&t))
		for i, name := range cols {
			idx, ok := m.colIndex[name]
			if !ok {
				continue
			}
			if err := setValue(fieldByIndex(rv, idx), vals[i]); err != nil {
				return nil, fmt.Errorf("orm: 列 %q 映射失败: %w", name, err)
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// scannerOf 目标字段是否实现 sql.Scanner（mapRows 传入的值经
// fieldByIndex 取自可寻址切片元素，恒可寻址；防御性检查 CanAddr）。
func scannerOf(fv reflect.Value) (sql.Scanner, bool) {
	if !fv.CanAddr() {
		return nil, false
	}
	sc, ok := fv.Addr().Interface().(sql.Scanner)
	return sc, ok
}

func setValue(fv reflect.Value, v any) error {
	if v == nil {
		switch fv.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			fv.Set(reflect.Zero(fv.Type()))
		}
		return nil
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := setValue(elem.Elem(), v); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	sv := reflect.ValueOf(v)
	if sv.Type() == fv.Type() {
		fv.Set(sv)
		return nil
	}
	// sql.Scanner 自定义类型（v1.4.0 B3）：非同型驱动值（如 MySQL/SQLite
	// DECIMAL 列返回 []byte → decimal.Decimal 字段）经 Scanner 装载。
	// 仅读路径——写入侧由 driver.Valuer（shopspring/decimal 已实现）与
	// pgx codec 既有机制覆盖。Scan 失败经 mapRows 包装列上下文。
	if sc, ok := scannerOf(fv); ok {
		if err := sc.Scan(v); err != nil {
			return fmt.Errorf("orm: Scanner 装载失败（驱动值 %T）: %w", v, err)
		}
		return nil
	}
	// 常见 pgx 驱动类型转换
	switch fv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch x := v.(type) {
		case int64:
			fv.SetInt(x)
			return nil
		case int32:
			fv.SetInt(int64(x))
			return nil
		case string:
			return scanFail(fv, v)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if x, ok := v.(int64); ok {
			fv.SetUint(uint64(x))
			return nil
		}
	case reflect.String:
		switch x := v.(type) {
		case string:
			fv.SetString(x)
			return nil
		case []byte:
			fv.SetString(string(x))
			return nil
		}
	case reflect.Bool:
		if x, ok := v.(bool); ok {
			fv.SetBool(x)
			return nil
		}
	case reflect.Struct: // time.Time / pgtype.Numeric / decimal 等
		// SQLite：TEXT 列存时间字符串 → time.Time（ADR-010）
		if fv.Type() == reflect.TypeOf(time.Time{}) {
			if str, ok := v.(string); ok {
				for _, layout := range []string{
					time.RFC3339Nano,
					"2006-01-02 15:04:05.999999999-07:00",
					"2006-01-02 15:04:05.999999999",
					"2006-01-02 15:04:05",
					time.RFC3339,
					"2006-01-02 15:04:05.999999999 -0700 MST", // Go time.Time.String()
				} {
					if t, err := time.Parse(layout, str); err == nil {
						fv.Set(reflect.ValueOf(t.UTC()))
						return nil
					}
				}
			}
		}
		if sv.Type().ConvertibleTo(fv.Type()) && sv.Type() != reflect.TypeOf(pgtype.Numeric{}) {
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
	}
	return scanFail(fv, v)
}

func scanFail(fv reflect.Value, v any) error {
	return errs.NewError("internal_error",
		fmt.Sprintf("orm: 无法从 %T(%q) 映射到 %s", v, v, fv.Type()))
}

func deref(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}

func setTime(rv reflect.Value, idx []int, t time.Time) {
	f := fieldByIndex(rv, idx)
	if f.IsValid() && f.CanSet() && f.Type() == reflect.TypeOf(time.Time{}) {
		f.Set(reflect.ValueOf(t))
	}
}

func joinCols(cols []string) string {
	return strings.Join(cols, ", ")
}

// joinColsDialect 方言感知列名拼接（引号包裹）。
func joinColsDialect(cols []string, d database.Dialect) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		q, err := database.QuoteIdent(c, d)
		if err != nil {
			panic(err)
		}
		out[i] = q
	}
	return strings.Join(out, ", ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// sql.NullTime 兼容导入占位（软删除列经 *time.Time 表达，避免 NULL 扫描问题）
