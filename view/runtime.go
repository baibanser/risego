package view

import (
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// runtime 持有缺失键策略，供编译期生成的 __rg* 内部函数使用。
// 内部函数名以 __rg 为前缀，用户不可注册（validateFuncs 已拒绝）。
type runtime struct {
	strict bool
}

func newRuntime(cfg Config) *runtime {
	return &runtime{strict: cfg.MissingKey == MissingKeyError}
}

func (r *runtime) funcs() template.FuncMap {
	return template.FuncMap{
		"__rgValue":        r.value,
		"__rgDig":          r.dig,
		"__rgKey":          rgKey,
		"__rgWindow":       rgWindow,
		"__rgMod":          rgMod,
		"__rgIn":           rgIn,
		"__rgNotIn":        rgNotIn,
		"__rgBetween":      rgBetween,
		"__rgNotBetween":   rgNotBetween,
		"__rgEmpty":        rgEmpty,
		"__rgPresent":      rgPresent,
		"__rgDefault":      rgDefault,
		"__rgOut":          rgOut,
		"__rgTruthy":       rgTruthy,
		"__rgNot":          func(v bool) bool { return !v },
		"__rgAnd":          func(a, b bool) bool { return a && b },
		"__rgOr":           func(a, b bool) bool { return a || b },
		"__rgEq":           func(a, b any) (bool, error) { return rgEq(a, b, false) },
		"__rgNe":           func(a, b any) (bool, error) { return rgEq(a, b, true) },
		"__rgGt":           rgOrdered(">"),
		"__rgGe":           rgOrdered(">="),
		"__rgLt":           rgOrdered("<"),
		"__rgLe":           rgOrdered("<="),
		"__rgNum":          rgNum,
		"__rgStr":          rgStr,
		"__rgUpper":        rgUpper,
		"__rgLower":        rgLower,
		"__rgTrim":         rgTrim,
		"__rgLength":       rgLength,
		"__rgDate":         rgDate,
		"__rgNumberFormat": rgNumberFormat,
		"__rgJSON":         rgJSON,
	}
}

// value 实现单段/直接取值：__rgValue(v) 归一化直接值；__rgValue(v,key) 单层查找。
func (r *runtime) value(v any, keys ...string) (any, error) {
	if len(keys) == 0 {
		return v, nil
	}
	cur := v
	for i, key := range keys {
		found, val, err := lookupKey(cur, key)
		if err != nil {
			return nil, err
		}
		if !found {
			return r.missing(strings.Join(keys[:i+1], "."))
		}
		cur = val
	}
	return cur, nil
}

// dig 实现多层安全取值；中间层为 nil/缺失按策略返回空串或 view.missing_key。
func (r *runtime) dig(v any, keys ...string) (any, error) {
	if len(keys) == 0 {
		return v, nil
	}
	cur := v
	for i, key := range keys {
		found, val, err := lookupKey(cur, key)
		if err != nil {
			return nil, err
		}
		if !found {
			return r.missing(strings.Join(keys[:i+1], "."))
		}
		cur = val
	}
	return cur, nil
}

func (r *runtime) missing(path string) (any, error) {
	if r.strict {
		return nil, errMissingKey(path)
	}
	return nil, nil
}

// __rgOut 把 nil 输出归一化为空串（缺失变量不输出 <no value>）。
func rgOut(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// lookupKey 在 map/struct/slice 上查找单个键。
// struct 字段不存在返回错误（拼写错误应尽早暴露）；map 缺键返回 found=false。
func lookupKey(v any, key string) (found bool, val any, err error) {
	if v == nil {
		return false, nil, nil
	}
	if m, ok := v.(map[string]any); ok {
		if val, found = m[key]; found {
			return true, val, nil
		}
		// 缺失时大小写不敏感兜底（struct 合并后的字段名为导出名，模板常用小写路径）
		found = false
		matchKey := ""
		for k := range m {
			if strings.EqualFold(k, key) {
				if found {
					return false, nil, nil // 多个大小写变体不猜
				}
				found = true
				matchKey = k
			}
		}
		if found {
			return true, m[matchKey], nil
		}
		return false, nil, nil
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false, nil, nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Map:
		kt := rv.Type().Key()
		kv, ok := convertMapKey(kt, key)
		if !ok {
			return false, nil, nil
		}
		mv := rv.MapIndex(kv)
		if !mv.IsValid() {
			return false, nil, nil
		}
		return true, mv.Interface(), nil
	case reflect.Struct:
		if !rv.CanInterface() {
			return false, nil, nil
		}
		if fv, ok := structField(rv, key); ok {
			return true, fv.Interface(), nil
		}
		return false, nil, fmt.Errorf("view: 结构体 %s 不存在字段 %q", rv.Type().String(), key)
	case reflect.Slice, reflect.Array:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= rv.Len() {
			return false, nil, nil
		}
		return true, rv.Index(idx).Interface(), nil
	}
	return false, nil, nil
}

func convertMapKey(kt reflect.Type, key string) (reflect.Value, bool) {
	if kt.Kind() == reflect.String {
		return reflect.ValueOf(key).Convert(kt), true
	}
	switch kt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if n, err := strconv.ParseInt(key, 10, 64); err == nil {
			v := reflect.New(kt).Elem()
			v.SetInt(n)
			return v, true
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n, err := strconv.ParseUint(key, 10, 64); err == nil {
			v := reflect.New(kt).Elem()
			v.SetUint(n)
			return v, true
		}
	}
	return reflect.Value{}, false
}

func structField(rv reflect.Value, key string) (reflect.Value, bool) {
	rt := rv.Type()
	// 精确匹配导出字段名
	if sf, ok := rt.FieldByName(key); ok && sf.IsExported() {
		if fv, ok := fieldByIndexSafe(rv, sf.Index); ok {
			return fv, true
		}
		return reflect.Value{}, false
	}
	// 大小写不敏感匹配（TP 模板习惯小写路径）
	var match *reflect.StructField
	count := 0
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		if strings.EqualFold(sf.Name, key) {
			f := sf
			match = &f
			count++
		}
	}
	if count == 1 && match != nil {
		if fv, ok := fieldByIndexSafe(rv, match.Index); ok {
			return fv, true
		}
		return reflect.Value{}, false
	}
	// json/db 标签匹配
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		for _, tagKey := range []string{"json", "db"} {
			tag := sf.Tag.Get(tagKey)
			if tag == "" || tag == "-" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if name == key {
				if fv, ok := fieldByIndexSafe(rv, sf.Index); ok {
					return fv, true
				}
			}
		}
	}
	return reflect.Value{}, false
}

// fieldByIndexSafe 按索引路径安全取值：嵌入指针为 nil（FieldByIndex 会 panic）、
// 值无效或不可 Interface 时返回 false。
func fieldByIndexSafe(rv reflect.Value, index []int) (reflect.Value, bool) {
	fv, err := rv.FieldByIndexErr(index)
	if err != nil || !fv.IsValid() || !fv.CanInterface() {
		return reflect.Value{}, false
	}
	return fv, true
}

func toInt64(v any) (int64, bool) {
	if v == nil {
		return 0, false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > uint64(^uint64(0)>>1) {
			return 0, false
		}
		return int64(u), true
	}
	return 0, false
}

// __rgKey 计算循环序号：切片/数组从 1 开始，map 返回键本身。
func rgKey(collection, index, val any) any {
	if collection != nil {
		rv := reflect.ValueOf(collection)
		for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				break
			}
			rv = rv.Elem()
		}
		switch rv.Kind() {
		case reflect.Slice, reflect.Array:
			if n, ok := toInt64(index); ok {
				return n + 1
			}
			return index
		case reflect.Map:
			return index
		}
	}
	if n, ok := toInt64(index); ok {
		return n + 1
	}
	return index
}

// rgEntry 是 volist 窗口循环的键值条目（产物模板内部使用）。
type rgEntry struct {
	Key   any
	Value any
}

// rgMod 计算 mod 属性（0 基循环索引对正整数取模）。
func rgMod(index, mod int) int {
	if mod <= 0 || index < 0 {
		return 0
	}
	return index % mod
}

// rgWindow 按 offset/length 窗口生成循环条目；slice/array 的 Key 为窗口内 1 起序号，
// map 保持键本身（按基本类型键排序，与模板 range 一致）。无效/空集合返回 nil。
func rgWindow(collection any, offset, length int) []rgEntry {
	if collection == nil {
		return nil
	}
	rv := reflect.ValueOf(collection)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if offset < 0 {
		offset = 0
	}
	start, end := 0, 0
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		start, end = windowBounds(n, offset, length)
		if start >= end {
			return nil
		}
		out := make([]rgEntry, 0, end-start)
		for j := start; j < end; j++ {
			if !rv.Index(j).CanInterface() {
				continue
			}
			out = append(out, rgEntry{Key: j - start + 1, Value: rv.Index(j).Interface()})
		}
		return out
	case reflect.Map:
		keys := rv.MapKeys()
		sort.SliceStable(keys, func(i, j int) bool { return compareMapKeys(keys[i], keys[j]) })
		n := len(keys)
		start, end = windowBounds(n, offset, length)
		if start >= end {
			return nil
		}
		out := make([]rgEntry, 0, end-start)
		for j := start; j < end; j++ {
			val := rv.MapIndex(keys[j])
			if !keys[j].CanInterface() || !val.IsValid() || !val.CanInterface() {
				continue
			}
			out = append(out, rgEntry{Key: keys[j].Interface(), Value: val.Interface()})
		}
		return out
	default:
		return nil
	}
}

func windowBounds(n, offset, length int) (int, int) {
	if offset > n {
		offset = n
	}
	start := offset
	end := n
	if length >= 0 && start+length < end {
		end = start + length
	}
	return start, end
}

func compareMapKeys(a, b reflect.Value) bool {
	for a.Kind() == reflect.Interface || a.Kind() == reflect.Pointer {
		if a.IsNil() || b.IsNil() {
			return false
		}
		a, b = a.Elem(), b.Elem()
	}
	switch a.Kind() {
	case reflect.String:
		return a.String() < b.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() < b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return a.Uint() < b.Uint()
	case reflect.Float32, reflect.Float64:
		return a.Float() < b.Float()
	case reflect.Bool:
		return !a.Bool() && b.Bool()
	}
	if a.CanInterface() && b.CanInterface() {
		return fmt.Sprint(a.Interface()) < fmt.Sprint(b.Interface())
	}
	return false
}

// rgIn 判断 v 是否在集合中：字符串按逗号拆分（TP explode 语义），slice/array/map 取元素，
// 其余按单元素比较；比较复用 rgEq 的宽松数值/字符串规则。
func rgIn(v, set any) (bool, error) {
	items := rgSetItems(set)
	for _, it := range items {
		eq, err := rgEq(v, it, false)
		if err != nil {
			return false, err
		}
		if eq {
			return true, nil
		}
	}
	return false, nil
}

func rgNotIn(v, set any) (bool, error) {
	ok, err := rgIn(v, set)
	if err != nil {
		return false, err
	}
	return !ok, nil
}

func rgSetItems(set any) []any {
	if set == nil {
		return nil
	}
	rv := reflect.ValueOf(set)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		parts := strings.Split(rv.String(), ",")
		out := make([]any, 0, len(parts))
		for _, p := range parts {
			out = append(out, strings.TrimSpace(p))
		}
		return out
	case reflect.Slice, reflect.Array:
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			if rv.Index(i).CanInterface() {
				out = append(out, rv.Index(i).Interface())
			}
		}
		return out
	case reflect.Map:
		keys := rv.MapKeys()
		sort.SliceStable(keys, func(i, j int) bool { return compareMapKeys(keys[i], keys[j]) })
		out := make([]any, 0, len(keys))
		for _, k := range keys {
			val := rv.MapIndex(k)
			if val.IsValid() && val.CanInterface() {
				out = append(out, val.Interface())
			}
		}
		return out
	default:
		return []any{set}
	}
}

// rgBetween 判断 low <= v <= high；边界来自逗号字符串或恰含 2 元素的 slice/array。
func rgBetween(v, bounds any) (bool, error) {
	low, high, err := rgBounds(bounds)
	if err != nil {
		return false, err
	}
	ge, err := rgOrdered(">=")(v, low)
	if err != nil {
		return false, err
	}
	le, err := rgOrdered("<=")(v, high)
	if err != nil {
		return false, err
	}
	return ge && le, nil
}

func rgNotBetween(v, bounds any) (bool, error) {
	ok, err := rgBetween(v, bounds)
	if err != nil {
		return false, err
	}
	return !ok, nil
}

func rgBounds(bounds any) (any, any, error) {
	if bounds == nil {
		return nil, nil, errExprType("between 需要两个边界值")
	}
	rv := reflect.ValueOf(bounds)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil, errExprType("between 需要两个边界值")
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		parts := strings.Split(rv.String(), ",")
		if len(parts) != 2 {
			return nil, nil, errExprType("between 的值必须包含两个逗号分隔边界")
		}
		return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), nil
	case reflect.Slice, reflect.Array:
		if rv.Len() != 2 || !rv.Index(0).CanInterface() || !rv.Index(1).CanInterface() {
			return nil, nil, errExprType("between 的值必须恰好包含两个边界")
		}
		return rv.Index(0).Interface(), rv.Index(1).Interface(), nil
	default:
		return nil, nil, errExprType(fmt.Sprintf("between 不支持的值类型 %T", bounds))
	}
}

func rgEmpty(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return true
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		s := rv.String()
		return s == "" || s == "0"
	case reflect.Bool:
		return !rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() == 0
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	}
	return false
}

func rgPresent(v any) bool { return !rgEmpty(v) }
func rgTruthy(v any) bool  { return !rgEmpty(v) }

// __rgDefault 仅 nil/空串时取默认值。
func rgDefault(v any, d string) any {
	if v == nil {
		return d
	}
	if s, ok := v.(string); ok && s == "" {
		return d
	}
	return v
}

// __rgNum 数值化任意值，失败返回 view.expr_type。
func rgNum(v any) (any, error) {
	n, ok := toNumber(v)
	if !ok {
		return nil, errExprType(fmt.Sprintf("无法把 %T (%v) 转换为数字", v, v))
	}
	return n, nil
}

func rgStr(v any) string {
	if v == nil {
		return ""
	}
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	}
	return fmt.Sprint(v)
}

// toNumber 返回 int64 或 float64。
func toNumber(v any) (any, bool) {
	if v == nil {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > uint64(^uint64(0)>>1) {
			return float64(u), true
		}
		return int64(u), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	case reflect.String:
		s := strings.TrimSpace(rv.String())
		if s == "" {
			return nil, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f, true
		}
		return nil, false
	}
	return nil, false
}

func numericCompare(a, b any) (int, bool) {
	na, oka := toNumber(a)
	nb, okb := toNumber(b)
	if !oka || !okb {
		return 0, false
	}
	if ia, ok := na.(int64); ok {
		if ib, ok := nb.(int64); ok {
			switch {
			case ia < ib:
				return -1, true
			case ia > ib:
				return 1, true
			default:
				return 0, true
			}
		}
	}
	fa := toFloat(na)
	fb := toFloat(nb)
	switch {
	case fa < fb:
		return -1, true
	case fa > fb:
		return 1, true
	default:
		return 0, true
	}
}

func toFloat(n any) float64 {
	if f, ok := n.(float64); ok {
		return f
	}
	if i, ok := n.(int64); ok {
		return float64(i)
	}
	return 0
}

func isBoolValue(v any) bool {
	if v == nil {
		return false
	}
	return reflect.TypeOf(v).Kind() == reflect.Bool
}

func rgEq(a, b any, negate bool) (bool, error) {
	eq := false
	if a == nil || b == nil {
		eq = a == nil && b == nil
	} else if _, okA := toNumber(a); okA {
		if _, okB := toNumber(b); okB {
			c, _ := numericCompare(a, b)
			eq = c == 0
		} else {
			eq = rgStr(a) == rgStr(b)
		}
	} else if isBoolValue(a) || isBoolValue(b) {
		eq = rgTruthy(a) == rgTruthy(b)
	} else {
		eq = rgStr(a) == rgStr(b)
	}
	if negate {
		return !eq, nil
	}
	return eq, nil
}

func rgOrdered(op string) func(a, b any) (bool, error) {
	return func(a, b any) (bool, error) {
		var c int
		an, aok := toNumber(a)
		bn, bok := toNumber(b)
		switch {
		case aok && bok:
			c, _ = numericCompare(an, bn)
		case stringKind(a) && stringKind(b):
			c = strings.Compare(rgStr(a), rgStr(b))
		default:
			return false, errExprType(fmt.Sprintf("类型不匹配：无法比较 %T 与 %T", a, b))
		}
		switch op {
		case ">":
			return c > 0, nil
		case ">=":
			return c >= 0, nil
		case "<":
			return c < 0, nil
		case "<=":
			return c <= 0, nil
		}
		return false, nil
	}
}

func stringKind(v any) bool {
	if v == nil {
		return false
	}
	return reflect.TypeOf(v).Kind() == reflect.String
}

// ---- 内置过滤器（M4）----

func filterString(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	switch s := v.(type) {
	case string:
		return s, nil
	case []byte:
		return string(s), nil
	}
	return "", errFilterType(fmt.Sprintf("期望字符串，得到 %T", v))
}

func rgUpper(v any) (string, error) {
	s, err := filterString(v)
	if err != nil {
		return "", err
	}
	return strings.ToUpper(s), nil
}

func rgLower(v any) (string, error) {
	s, err := filterString(v)
	if err != nil {
		return "", err
	}
	return strings.ToLower(s), nil
}

func rgTrim(v any) (string, error) {
	s, err := filterString(v)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func rgLength(v any) (int, error) {
	if v == nil {
		return 0, nil
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return 0, nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.String:
		return utf8.RuneCountInString(rv.String()), nil
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len(), nil
	}
	return 0, errFilterType(fmt.Sprintf("length 不支持类型 %T", v))
}

func rgDate(v any, goLayout string) (string, error) {
	if v == nil {
		return "", nil
	}
	switch t := v.(type) {
	case time.Time:
		return t.Format(goLayout), nil
	case *time.Time:
		if t == nil {
			return "", nil
		}
		return t.Format(goLayout), nil
	}
	return "", errFilterType(fmt.Sprintf("date 期望 time.Time，得到 %T", v))
}

func rgNumberFormat(v any, dec int) (string, error) {
	n, ok := toNumber(v)
	if !ok {
		return "", errFilterType(fmt.Sprintf("number_format 期望数值，得到 %T", v))
	}
	if dec < 0 {
		dec = 0
	}
	f := toFloat(n)
	scale := math.Pow10(dec)
	f = math.Round(f*scale) / scale
	s := strconv.FormatFloat(f, 'f', dec, 64)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i:]
	}
	if len(intPart) > 3 {
		var b strings.Builder
		first := len(intPart) % 3
		if first > 0 {
			b.WriteString(intPart[:first])
			if len(intPart) > first {
				b.WriteByte(',')
			}
		}
		for i := first; i < len(intPart); i += 3 {
			b.WriteString(intPart[i : i+3])
			if i+3 < len(intPart) {
				b.WriteByte(',')
			}
		}
		intPart = b.String()
	}
	if neg {
		intPart = "-" + intPart
	}
	return intPart + frac, nil
}

func rgJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", errFilterType(fmt.Sprintf("json 序列化失败: %v", err))
	}
	return string(b), nil
}
