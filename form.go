package risego

import (
	"fmt"
	"reflect"
	"strconv"
)

func fmtSscan(s string, dst any) (int, error) { return fmt.Sscan(s, dst) }

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(v)
	}
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case float64: // JSON 数字
		return int64(x)
	case int:
		return int64(x)
	case int64:
		return x
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	case bool:
		if x {
			return 1
		}
		return 0
	}
	return 0
}

// fillForm 反射填充 string/int/bool/float 字段（M1 最小实现，
// 嵌套结构与时间类型 M2 扩展）。查找顺序：form 标签 → json 标签 → 字段名小写。
func fillForm(src map[string][]string, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errInvalid("Bind 目标必须为非 nil 指针")
	}
	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return errInvalid("Bind 目标必须为结构体指针")
	}
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		key := f.Tag.Get("form")
		if key == "" {
			key = f.Tag.Get("json")
		}
		if key == "" {
			key = lower(f.Name)
		}
		if key == "-" {
			continue
		}
		vs, ok := src[key]
		if !ok || len(vs) == 0 {
			continue
		}
		fv := rv.Field(i)
		if !fv.CanSet() {
			continue
		}
		if err := setPrimitive(fv, vs[0]); err != nil {
			return err
		}
	}
	return nil
}

func setPrimitive(fv reflect.Value, s string) error {
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return errInvalid(fmt.Sprintf("字段 %s 需要整数，得到 %q", lower(fv.Type().Name()), s))
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return errInvalid(fmt.Sprintf("字段 %s 需要无符号整数，得到 %q", lower(fv.Type().Name()), s))
		}
		fv.SetUint(n)
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return errInvalid(fmt.Sprintf("字段 %s 需要布尔值，得到 %q", lower(fv.Type().Name()), s))
		}
		fv.SetBool(b)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return errInvalid(fmt.Sprintf("字段 %s 需要数字，得到 %q", lower(fv.Type().Name()), s))
		}
		fv.SetFloat(n)
	default:
		// 结构/时间/切片等复杂类型 M2 扩展
	}
	return nil
}

func lower(s string) string {
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}
