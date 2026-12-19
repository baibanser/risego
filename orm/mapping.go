package orm

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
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
	plan := m.planFor(cols)
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		var t T
		// T 为结构体（orm.New 拒绝指针模型）：直接 Elem 取可寻址值，省去每行指针循环。
		rv := reflect.ValueOf(&t).Elem()
		for i := range plan {
			p := &plan[i]
			var fv reflect.Value
			if len(p.idx) == 1 {
				fv = rv.Field(p.idx[0]) // 常见单级字段快路径
			} else {
				fv = fieldByIndex(rv, p.idx)
			}
			if err := setValue(fv, vals[p.col]); err != nil {
				return nil, fmt.Errorf("orm: 列 %q 映射失败: %w", cols[p.col], err)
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
	sv := reflect.ValueOf(v)
	// 同型值直接赋值（保持在 Valuer 归一化与指针解包之前，避免同型 Valuer+非 Scanner 类型回归）。
	if sv.Type() == fv.Type() {
		fv.Set(sv)
		return nil
	}
	// v1.7.15：驱动值实现 driver.Valuer（如 pgtype.Numeric → 文本）先归一化，
	// 再交给指针解包/目标字段的 sql.Scanner（如 shopspring/decimal），无需注册 codec。
	if valuer, ok := v.(driver.Valuer); ok {
		converted, verr := valuer.Value()
		if verr != nil {
			return fmt.Errorf("orm: driver.Valuer 取值失败: %w", verr)
		}
		if converted == nil {
			switch fv.Kind() {
			case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
				fv.Set(reflect.Zero(fv.Type()))
			}
			return nil
		}
		return setValue(fv, converted)
	}
	if fv.Kind() == reflect.Pointer {
		elem := reflect.New(fv.Type().Elem())
		if err := setValue(elem.Elem(), v); err != nil {
			return err
		}
		fv.Set(elem)
		return nil
	}
	sv = reflect.ValueOf(v)
	if sv.Type() == fv.Type() {
		fv.Set(sv)
		return nil
	}
	// sql.Scanner 自定义类型（v1.4.0 B3）：非同型驱动值经 Scanner 装载。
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
		n, ok := toInt64(v)
		if !ok || fv.OverflowInt(n) {
			return scanFail(fv, v)
		}
		fv.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u, ok := toUint64(v)
		if !ok || fv.OverflowUint(u) {
			return scanFail(fv, v)
		}
		fv.SetUint(u)
		return nil
	case reflect.String:
		switch x := v.(type) {
		case string:
			fv.SetString(x)
			return nil
		case []byte:
			fv.SetString(string(x))
			return nil
		case [16]byte:
			// PostgreSQL UUID 列经 pgx Values() 返回 [16]byte（ADR-011 UUID 字符串主键）
			fv.SetString(fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16]))
			return nil
		}
	case reflect.Bool:
		if x, ok := v.(bool); ok {
			fv.SetBool(x)
			return nil
		}
	case reflect.Struct: // time.Time / pgtype.Numeric / decimal 等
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
	}
	return scanFail(fv, v)
}

func scanFail(fv reflect.Value, v any) error {
	return errs.NewError("internal_error",
		fmt.Sprintf("orm: 无法从 %T(%q) 映射到 %s", v, v, fv.Type()))
}

const maxInt64Uint64 uint64 = 1<<63 - 1

// toInt64 将驱动整数值安全转为 int64（目标位宽溢出由调用方 OverflowInt 判定）。
func toInt64(v any) (int64, bool) {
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
		if uint64(x) > maxInt64Uint64 {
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
		if x > maxInt64Uint64 {
			return 0, false
		}
		return int64(x), true
	}
	return 0, false
}

// toUint64 将驱动整数值安全转为 uint64（拒绝负值；目标位宽溢出由调用方 OverflowUint 判定）。
func toUint64(v any) (uint64, bool) {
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

// joinQuotedCols 列名拼接（PostgreSQL 标识符引号包裹）。
func joinQuotedCols(cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		q, err := database.QuoteIdent(c)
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
