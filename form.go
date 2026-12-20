package risego

import (
	"encoding"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

var (
	timeType    = reflect.TypeOf(time.Time{})
	timePtrType = reflect.TypeOf((*time.Time)(nil))
)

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

func toInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64: // JSON 数字
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x ||
			x < -9223372036854775808.0 || x >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(x), true
	case int:
		return int64(x), true
	case int64:
		return x, true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// bindInvalid 表单/query 绑定错误：invalid_argument（422，文档 06 §4）。
func bindInvalid(format string, args ...any) *errs.Error {
	return errs.ErrInvalid.WithMessage(fmt.Sprintf(format, args...))
}

// fillForm 反射填充表单/查询参数（v1.4.0 A1：完整类型矩阵）。
// 字段匹配顺序：form 标签 → json 标签 → 字段名小写；"-" 显式跳过。
// 类型支持：
//   - 标量：string/int/uint/bool/float（取首个值，解析失败报错）；
//   - time.Time 与 *time.Time：RFC3339（与 JSON 路径 encoding/json 语义对齐）；
//   - 嵌套 struct：展平递归（内层字段标签匹配顶层 key，gin/echo 事实标准）；
//     嵌套字段自身携带 form/json 标签 → 报错；
//   - 切片：重复键（?ids=1&ids=2），元素为标量或 time.Time；
//   - 数组：同切片但长度必须精确匹配；
//   - map/func/chan/接口/其他指针：不支持 → 报错（兼容层 Input/Only 或业务层处理）。
//
// 键缺失的字段保留零值；无法处理的类型不再静默丢弃（v1.3.3 前行为），一律报错。
func fillForm(src map[string][]string, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errInvalid("Bind 目标必须为非 nil 指针")
	}
	rv = rv.Elem()
	if rv.Kind() != reflect.Struct {
		return errInvalid("Bind 目标必须为结构体指针")
	}
	return fillStruct(src, rv, "")
}

// fillStruct 递归填充结构体字段；prefix 为错误消息中的字段路径（嵌套用 A.B）。
// formTagName 取 struct tag 的键名部分，剥离 ,omitempty 等选项（v1.7.3）。
func formTagName(tag string) string {
	if i := strings.IndexByte(tag, ','); i >= 0 {
		tag = tag[:i]
	}
	return strings.TrimSpace(tag)
}

func fillStruct(src map[string][]string, rv reflect.Value, prefix string) error {
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		key := formTagName(f.Tag.Get("form"))
		if key == "" {
			key = formTagName(f.Tag.Get("json"))
		}
		if key == "" {
			key = lower(f.Name)
		}
		if key == "-" {
			continue
		}
		path := f.Name
		if prefix != "" {
			path = prefix + "." + f.Name
		}
		fv := rv.Field(i)
		if !fv.CanSet() {
			continue
		}
		// 自定义文本反序列化类型（如 orm.Optional[T]）：键缺失保持零值/None，键存在才调用 UnmarshalText。
		if f.Type != timeType && f.Type != timePtrType && f.Type.Kind() != reflect.Pointer && fv.CanAddr() {
			if tu, ok := fv.Addr().Interface().(encoding.TextUnmarshaler); ok {
				vs, exists := src[key]
				if !exists || len(vs) == 0 {
					continue
				}
				if err := tu.UnmarshalText([]byte(vs[0])); err != nil {
					return bindInvalid("字段 %s 文本解析失败: %v", path, err)
				}
				continue
			}
		}
		// 嵌套结构体：展平递归（time.Time 除外）
		if fv.Kind() == reflect.Struct && f.Type != timeType {
			if f.Tag.Get("form") != "" || f.Tag.Get("json") != "" {
				return bindInvalid("字段 %s：嵌套结构体不支持 form/json 标签（展平递归按内层字段标签匹配顶层 key）", path)
			}
			if err := fillStruct(src, fv, path); err != nil {
				return err
			}
			continue
		}
		vs, ok := src[key]
		if !ok || len(vs) == 0 {
			continue // 键缺失 → 跳过（零值保留）
		}
		if err := setField(fv, vs, path); err != nil {
			return err
		}
	}
	return nil
}

// setField 按目标类型分派：time/标量取首值；切片/数组消费全部重复键。
func setField(fv reflect.Value, vs []string, path string) error {
	if fv.Type() == timeType {
		return setTime(fv, vs[0], path)
	}
	if fv.Type() == timePtrType {
		if fv.IsNil() {
			fv.Set(reflect.New(timeType))
		}
		return setTime(fv.Elem(), vs[0], path)
	}
	switch fv.Kind() {
	case reflect.Slice:
		out := reflect.MakeSlice(fv.Type(), 0, len(vs))
		for _, v := range vs {
			ev := reflect.New(fv.Type().Elem()).Elem()
			if err := setPrimitive(ev, v, path); err != nil {
				return err
			}
			out = reflect.Append(out, ev)
		}
		fv.Set(out)
		return nil
	case reflect.Array:
		if len(vs) != fv.Type().Len() {
			return bindInvalid("字段 %s 需要恰好 %d 个值，得到 %d 个", path, fv.Type().Len(), len(vs))
		}
		for i, v := range vs {
			ev := reflect.New(fv.Type().Elem()).Elem()
			if err := setPrimitive(ev, v, path); err != nil {
				return err
			}
			fv.Index(i).Set(ev)
		}
		return nil
	}
	return setPrimitive(fv, vs[0], path)
}

// setTime RFC3339 解析；空串/非法均报错（显式契约，不做静默零值）。
func setTime(fv reflect.Value, s, path string) error {
	if s == "" {
		return bindInvalid("字段 %s 需要时间（RFC3339），得到空串", path)
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return bindInvalid("字段 %s 需要时间（RFC3339），得到 %q", path, s)
	}
	fv.Set(reflect.ValueOf(t))
	return nil
}

// setPrimitive 标量赋值（含切片元素路径）；time.Time 与 *time.Time 由调用方分派，
// 此处兜底切片元素中的指针时间。
func setPrimitive(fv reflect.Value, s string, path string) error {
	if fv.Type() == timeType {
		return setTime(fv, s, path)
	}
	if fv.Type() == timePtrType {
		if fv.IsNil() {
			fv.Set(reflect.New(timeType))
		}
		return setTime(fv.Elem(), s, path)
	}
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(s, 10, fv.Type().Bits())
		if err != nil || fv.OverflowInt(n) {
			return bindInvalid("字段 %s 需要 %s 范围内的整数，得到 %q", path, fv.Type(), s)
		}
		fv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, fv.Type().Bits())
		if err != nil || fv.OverflowUint(n) {
			return bindInvalid("字段 %s 需要 %s 范围内的无符号整数，得到 %q", path, fv.Type(), s)
		}
		fv.SetUint(n)
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return bindInvalid("字段 %s 需要布尔值，得到 %q", path, s)
		}
		fv.SetBool(b)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(s, fv.Type().Bits())
		if err != nil || fv.OverflowFloat(n) {
			return bindInvalid("字段 %s 需要 %s 范围内的数字，得到 %q", path, fv.Type(), s)
		}
		fv.SetFloat(n)
	default:
		return bindInvalid("字段 %s：类型 %s 不支持表单绑定（仅标量/time.Time/嵌套 struct/切片与数组；map 等请使用 Input/Only）", path, fv.Type())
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
