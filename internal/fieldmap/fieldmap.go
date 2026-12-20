// Package fieldmap 提供 ORM 与 database.Scan 共享的字段值转换核心。
// 仅依赖标准库；差异行为通过 Options 策略开关保留，不改变公开 API。
package fieldmap

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
)

// Options 控制两侧既有差异；零值对应 ORM 读/回填语义。
type Options struct {
	// AllowFloat 允许 float32/float64 -> float32/float64（raw database.Scan=true；ORM=false）。
	AllowFloat bool
	// AllowEmptyInterface 允许将任意值赋给空接口字段（raw Scan=true；ORM=false）。
	AllowEmptyInterface bool
	// Assignable 使用 AssignableTo 判断直接赋值（raw Scan=true；ORM 仅精确同型）。
	Assignable bool
	// ValuerBeforeSameType 先执行 driver.Valuer 再判同型（raw Scan=true；ORM 先同型）。
	ValuerBeforeSameType bool
}

// OpKind 标识失败阶段，供外层包装保持既有 errs 文案/错误码。
type OpKind uint8

const (
	KindConvert OpKind = iota
	KindNotSettable
	KindValuer
	KindScanner
)

// OpError 将失败阶段与底层错误一起返回；Unwrap 保留底层 cause。
type OpError struct {
	Kind OpKind
	Err  error
}

func (e *OpError) Error() string {
	if e.Err != nil {
		if e.Kind == KindNotSettable {
			return "字段不可设置"
		}
		return e.Err.Error()
	}
	return "fieldmap 转换失败"
}

func (e *OpError) Unwrap() error { return e.Err }

func opErr(kind OpKind, err error) error { return &OpError{Kind: kind, Err: err} }

func zeroNilable(dst reflect.Value) {
	switch dst.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
		dst.Set(reflect.Zero(dst.Type()))
	}
}

// SetValue 将驱动值 src 写入可设置的 dst；策略差异由 opt 控制。
func SetValue(dst reflect.Value, src any, opt Options) error {
	if !dst.IsValid() || !dst.CanSet() {
		return opErr(KindNotSettable, errors.New("字段不可设置"))
	}
	if src == nil {
		zeroNilable(dst)
		return nil
	}
	sv := reflect.ValueOf(src)
	// ORM 语义：同型直赋先于 Valuer（避免同型 Valuer+非 Scanner 类型回归）。
	if !opt.ValuerBeforeSameType && sv.Type() == dst.Type() {
		dst.Set(sv)
		return nil
	}
	if valuer, ok := src.(driver.Valuer); ok {
		converted, err := valuer.Value()
		if err != nil {
			return opErr(KindValuer, err)
		}
		if converted == nil {
			return SetValue(dst, nil, opt)
		}
		return SetValue(dst, converted, opt)
	}
	if dst.Kind() == reflect.Pointer {
		elem := reflect.New(dst.Type().Elem())
		if err := SetValue(elem.Elem(), src, opt); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	}
	sv = reflect.ValueOf(src)
	if !opt.ValuerBeforeSameType {
		if sv.Type() == dst.Type() {
			dst.Set(sv)
			return nil
		}
	} else if opt.Assignable && sv.Type().AssignableTo(dst.Type()) {
		dst.Set(sv)
		return nil
	}
	if dst.CanAddr() {
		if sc, ok := dst.Addr().Interface().(sql.Scanner); ok {
			if err := sc.Scan(src); err != nil {
				return opErr(KindScanner, err)
			}
			return nil
		}
	}
	switch dst.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := ToInt64(src)
		if ok && !dst.OverflowInt(n) {
			dst.SetInt(n)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u, ok := ToUint64(src)
		if ok && !dst.OverflowUint(u) {
			dst.SetUint(u)
			return nil
		}
	case reflect.String:
		switch x := src.(type) {
		case string:
			dst.SetString(x)
			return nil
		case []byte:
			dst.SetString(string(x))
			return nil
		case [16]byte:
			dst.SetString(fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16]))
			return nil
		}
	case reflect.Bool:
		if x, ok := src.(bool); ok {
			dst.SetBool(x)
			return nil
		}
	case reflect.Float32, reflect.Float64:
		if opt.AllowFloat {
			switch x := src.(type) {
			case float64:
				dst.SetFloat(x)
				return nil
			case float32:
				dst.SetFloat(float64(x))
				return nil
			}
		}
	case reflect.Struct:
		if sv.Type().ConvertibleTo(dst.Type()) {
			dst.Set(sv.Convert(dst.Type()))
			return nil
		}
	case reflect.Slice:
		if dst.Type().Elem().Kind() == reflect.Uint8 {
			switch x := src.(type) {
			case []byte:
				dst.SetBytes(x)
				return nil
			case string:
				dst.SetBytes([]byte(x))
				return nil
			}
		}
		// 数组/切片逐元素转换（PG 数组经 pgx 驱动值为 []any；目标可为 []string/[]int32 等）。
		if sv.Kind() == reflect.Slice || sv.Kind() == reflect.Array {
			n := sv.Len()
			out := reflect.MakeSlice(dst.Type(), n, n)
			for i := 0; i < n; i++ {
				ev := sv.Index(i)
				var elem any
				if ev.Kind() == reflect.Interface {
					if !ev.IsNil() {
						elem = ev.Elem().Interface()
					}
				} else {
					elem = ev.Interface()
				}
				if err := SetValue(out.Index(i), elem, opt); err != nil {
					return opErr(KindConvert, fmt.Errorf("数组元素 %d 映射失败: %w", i, err))
				}
			}
			dst.Set(out)
			return nil
		}
	case reflect.Interface:
		if dst.NumMethod() == 0 && (opt.AllowEmptyInterface || opt.Assignable) {
			dst.Set(sv)
			return nil
		}
	}
	return opErr(KindConvert, fmt.Errorf("无法从 %T 映射到 %s", src, dst.Type()))
}

const maxInt64Uint64 uint64 = 1<<63 - 1

// ToInt64 将驱动整数值安全转为 int64（目标位宽溢出由调用方判断）。
func ToInt64(v any) (int64, bool) {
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

// ToUint64 将驱动整数值安全转为 uint64（拒绝负值）。
func ToUint64(v any) (uint64, bool) {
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
