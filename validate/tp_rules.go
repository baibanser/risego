package validate

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/baibanser/risego/v2/errs"
)

// tpRule 是解析后的单条 TP 规则；只读并可在并发请求间共享。
type tpRule struct {
	name    string // 规范规则名（如 require/in/notIn）
	display string // FieldError.Rule 展示名（旧 6 规则保持 required/oneof 等）
	arg     string
	hasArg  bool
	custom  bool           // 实例级注入规则（RuleFunc）
	re      *regexp.Regexp // regex 规则预编译
	layout  string         // dateFormat 转换后的 Go layout
}

var tpRuleAliases = map[string]string{
	"require":     "require",
	"required":    "require",
	"number":      "number",
	"integer":     "integer",
	"float":       "float",
	"boolean":     "boolean",
	"email":       "email",
	"array":       "array",
	"accepted":    "accepted",
	"alpha":       "alpha",
	"alphanum":    "alphaNum",
	"alphadash":   "alphaDash",
	"chs":         "chs",
	"chsalpha":    "chsAlpha",
	"chsalphanum": "chsAlphaNum",
	"chsdash":     "chsDash",
	"url":         "url",
	"ip":          "ip",
	"mobile":      "mobile",
	"idcard":      "idCard",
	"zip":         "zip",
	"macaddr":     "macAddr",
	"activeurl":   "activeUrl",
	"in":          "in",
	"notin":       "notIn",
	"between":     "between",
	"notbetween":  "notBetween",
	"length":      "length",
	"max":         "max",
	"min":         "min",
	"confirm":     "confirm",
	"different":   "different",
	"eq":          "eq",
	"same":        "eq",
	"=":           "eq",
	"egt":         "egt",
	">=":          "egt",
	"gt":          "gt",
	">":           "gt",
	"elt":         "elt",
	"<=":          "elt",
	"lt":          "lt",
	"<":           "lt",
	"date":        "date",
	"dateformat":  "dateFormat",
	"regex":       "regex",
	"regexp":      "regex",
	"after":       "after",
	"before":      "before",
	"afterwith":   "afterWith",
	"beforewith":  "beforeWith",
	"requireif":   "requireIf",
	"requirewith": "requireWith",
}

// tpInjectableRules 是需经实例级 WithRule 注入回调才能使用的 TP 规则名。
var tpInjectableRules = map[string]string{
	"requirecallback": "requireCallback",
	"unique":          "unique",
}

func canonicalRuleName(raw string) (string, bool) {
	name, ok := tpRuleAliases[strings.ToLower(strings.TrimSpace(raw))]
	return name, ok
}

func displayRuleName(name string) string {
	switch name {
	case "require":
		return "required"
	case "in":
		return "oneof"
	default:
		return name
	}
}

func sortStrings(s []string) { sort.Strings(s) }

// parseRuleSpec 解析 TP 规则串（"require|min:3|max:30"）；custom 为实例注入规则表。
// 未支持规则（含未注入回调的 unique/requireCallback）返回明确错误，不 panic。
func parseRuleSpec(spec string, custom map[string]injectedRule) ([]tpRule, error) {
	parts := strings.Split(spec, "|")
	rules := make([]tpRule, 0, len(parts))
	for _, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		nameRaw, arg, hasArg := strings.Cut(p, ":")
		nameRaw = strings.TrimSpace(nameRaw)
		if name, ok := canonicalRuleName(nameRaw); ok {
			r := tpRule{name: name, display: displayRuleName(name), arg: arg, hasArg: hasArg}
			if err := prepareTPRule(&r); err != nil {
				return nil, errs.NewError("invalid_argument",
					fmt.Sprintf("validate: 规则 %q 参数非法（规则集 %q）：%v", nameRaw, spec, err))
			}
			rules = append(rules, r)
			continue
		}
		key := strings.ToLower(nameRaw)
		if ir, ok := custom[key]; ok {
			rules = append(rules, tpRule{name: ir.name, display: ir.name, arg: arg, hasArg: hasArg, custom: true})
			continue
		}
		if canonical, ok := tpInjectableRules[key]; ok {
			return nil, errs.NewError("invalid_argument",
				fmt.Sprintf("validate: 规则 %q 需通过 validate.New(validate.WithRule(%q, fn)) 注入实例回调后使用（规则集 %q）", nameRaw, canonical, spec))
		}
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("validate: 未支持的 TP 规则 %q（规则集 %q）", nameRaw, spec))
	}
	return rules, nil
}

func prepareTPRule(r *tpRule) error {
	if r.custom {
		return nil
	}
	switch r.name {
	case "min", "max":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("%s 需要数字参数", r.name)
		}
		n, err := strconv.Atoi(r.arg)
		if err != nil || n < 0 {
			return fmt.Errorf("%s 需要非负整数参数，得到 %q", r.name, r.arg)
		}
	case "length":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("length 需要 n 或 min,max 参数")
		}
		parts := strings.Split(r.arg, ",")
		if len(parts) > 2 {
			return fmt.Errorf("length 参数最多两段")
		}
		var prev int
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 {
				return fmt.Errorf("length 需要非负整数参数，得到 %q", p)
			}
			if i == 1 && n < prev {
				return fmt.Errorf("length 范围下限不能大于上限")
			}
			prev = n
		}
	case "between", "notBetween":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("%s 需要 min,max 参数", r.name)
		}
		parts := strings.Split(r.arg, ",")
		if len(parts) != 2 {
			return fmt.Errorf("%s 需要 min,max 参数", r.name)
		}
		if _, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err != nil {
			return fmt.Errorf("%s 下限非法: %q", r.name, parts[0])
		}
		if _, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err != nil {
			return fmt.Errorf("%s 上限非法: %q", r.name, parts[1])
		}
	case "in", "notIn":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("%s 需要逗号分隔的候选值", r.name)
		}
	case "eq", "egt", "gt", "elt", "lt":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("%s 需要参数", r.name)
		}
	case "different", "requireWith":
		if !r.hasArg || strings.TrimSpace(r.arg) == "" {
			return fmt.Errorf("%s 需要目标字段名", r.name)
		}
	case "requireIf":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("requireIf 需要 field,value 参数")
		}
		field, _, found := strings.Cut(r.arg, ",")
		if strings.TrimSpace(field) == "" || !found {
			return fmt.Errorf("requireIf 需要 field,value 参数")
		}
	case "regex":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("regex 需要正则表达式参数")
		}
		re, err := compileTPRegex(r.arg)
		if err != nil {
			return err
		}
		r.re = re
	case "dateFormat":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("dateFormat 需要格式参数")
		}
		layout, err := phpDateFormatToGoLayout(r.arg)
		if err != nil {
			return err
		}
		r.layout = layout
	case "ip":
		if r.hasArg && r.arg != "" && !strings.EqualFold(r.arg, "ipv4") && !strings.EqualFold(r.arg, "ipv6") {
			return fmt.Errorf("ip 参数仅支持 ipv4/ipv6")
		}
	case "after", "before":
		if !r.hasArg || r.arg == "" {
			return fmt.Errorf("%s 需要日期参数", r.name)
		}
		if _, ok := parseTPDate(r.arg); !ok {
			return fmt.Errorf("%s 日期参数非法: %q", r.name, r.arg)
		}
	case "afterWith", "beforeWith":
		if !r.hasArg || strings.TrimSpace(r.arg) == "" {
			return fmt.Errorf("%s 需要目标字段名", r.name)
		}
	case "confirm", "trim", "ipv4", "ipv6":
		// optional arg
	}
	return nil
}

func compileTPRegex(arg string) (*regexp.Regexp, error) {
	var pattern string
	if strings.HasPrefix(arg, "/") {
		last := strings.LastIndex(arg, "/")
		if last > 0 {
			pattern = arg[1:last]
			var flags strings.Builder
			for _, f := range arg[last+1:] {
				switch f {
				case 'i', 'm', 's':
					flags.WriteRune(f)
				case 'u':
					// Go regexp 默认 UTF-8，忽略 u
				default:
					return nil, fmt.Errorf("regex 不支持标志 %q", string(f))
				}
			}
			if flags.Len() > 0 {
				pattern = "(?" + flags.String() + ")" + pattern
			}
		} else {
			pattern = "^(?:" + arg + ")$"
		}
	} else {
		pattern = "^(?:" + arg + ")$"
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("regex 编译失败: %v", err)
	}
	return re, nil
}

// phpDateFormatToGoLayout 将常用 PHP date() 格式 token 转换为 Go time layout。
func phpDateFormatToGoLayout(format string) (string, error) {
	var b strings.Builder
	runes := []rune(format)
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if ch == '\\' && i+1 < len(runes) {
			i++
			b.WriteRune(runes[i])
			continue
		}
		var tok string
		switch ch {
		case 'Y':
			tok = "2006"
		case 'y':
			tok = "06"
		case 'm':
			tok = "01"
		case 'n':
			tok = "1"
		case 'd':
			tok = "02"
		case 'j':
			tok = "2"
		case 'H':
			tok = "15"
		case 'h':
			tok = "03"
		case 'g':
			tok = "3"
		case 'i':
			tok = "04"
		case 's':
			tok = "05"
		case 'T':
			tok = "MST"
		default:
			if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') {
				return "", fmt.Errorf("dateFormat 不支持格式 token %q（支持 Y,y,m,n,d,j,H,h,g,i,s,T）", string(ch))
			}
			b.WriteRune(ch)
			continue
		}
		b.WriteString(tok)
	}
	if b.Len() == 0 {
		return "", fmt.Errorf("dateFormat 不能为空")
	}
	return b.String(), nil
}

func parseTPDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
		"2006/01/02 15:04:05",
		"2006/01/02",
		time.RFC1123,
		time.RFC822,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// --- 求值辅助 ---

func indirectValue(v any) (reflect.Value, bool) {
	if v == nil {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	return rv, true
}

func isNilLikeOrEmptyString(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return true
		}
		return isNilLikeOrEmptyString(rv.Elem().Interface())
	case reflect.String:
		return rv.Len() == 0
	default:
		return false
	}
}

func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return true
		}
		return isEmptyValue(rv.Elem().Interface())
	case reflect.String:
		return rv.Len() == 0
	case reflect.Bool:
		return !rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() == 0
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Struct:
		if t, ok := rv.Interface().(time.Time); ok {
			return t.IsZero()
		}
		return false
	default:
		return rv.IsZero()
	}
}

func scalarString(v any) (string, bool) {
	rv, ok := indirectValue(v)
	if !ok {
		return "", false
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), true
	case reflect.Bool:
		if rv.Bool() {
			return "1", true
		}
		return "", true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10), true
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'f', -1, 64), true
	default:
		return "", false
	}
}

func toFloat(v any) (float64, bool) {
	rv, ok := indirectValue(v)
	if !ok {
		return 0, false
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case reflect.String:
		s := strings.TrimSpace(rv.String())
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func tpValueLen(v any) (int, bool) {
	rv, ok := indirectValue(v)
	if !ok {
		return 0, false
	}
	switch rv.Kind() {
	case reflect.String:
		return utf8.RuneCountInString(rv.String()), true
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len(), true
	default:
		s, ok := scalarString(rv.Interface())
		if !ok {
			return 0, false
		}
		return utf8.RuneCountInString(s), true
	}
}

func strictEqual(a, b any) bool {
	ra, oka := indirectValue(a)
	rb, okb := indirectValue(b)
	if !oka || !okb {
		return !oka && !okb
	}
	return reflect.DeepEqual(ra.Interface(), rb.Interface())
}

func looseEqualWithString(v any, s string) bool {
	if f, ok := toFloat(v); ok {
		if g, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return f == g
		}
	}
	sv, ok := scalarString(v)
	if !ok {
		return false
	}
	return sv == s
}

func looseEqual(a, b any) bool {
	if fa, oka := toFloat(a); oka {
		if fb, okb := toFloat(b); okb {
			return fa == fb
		}
	}
	sa, oka := scalarString(a)
	sb, okb := scalarString(b)
	if oka && okb {
		return sa == sb
	}
	return strictEqual(a, b)
}

func lookupTPData(data map[string]any, key string) (any, bool) {
	if data == nil {
		return nil, false
	}
	if v, ok := data[key]; ok {
		return v, true
	}
	if !strings.Contains(key, ".") {
		return nil, false
	}
	var cur any = data
	for _, part := range strings.Split(key, ".") {
		rv, ok := indirectValue(cur)
		if !ok || rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		mv := rv.MapIndex(reflect.ValueOf(part).Convert(rv.Type().Key()))
		if !mv.IsValid() {
			return nil, false
		}
		cur = mv.Interface()
	}
	return cur, true
}

// --- 规则求值 ---

func shouldSkipTPRule(r tpRule, val any) bool {
	if strings.HasPrefix(strings.ToLower(r.name), "require") {
		return false
	}
	return isNilLikeOrEmptyString(val)
}

type tpLookup func(string) (any, bool)

type evalEnv struct {
	ctx      context.Context
	rules    map[string]injectedRule
	data     map[string]any
	lookup   tpLookup
	messages map[string]string
}

func evalTPField(field string, rules []tpRule, val any, env *evalEnv) (*FieldError, error) {
	for _, r := range rules {
		if shouldSkipTPRule(r, val) {
			continue
		}
		if r.custom {
			fe, err := evalCustomRule(field, r, val, env)
			if err != nil {
				return nil, err
			}
			if fe != nil {
				return fe, nil
			}
			continue
		}
		if tpRulePasses(r, val, env.lookup, field) {
			continue
		}
		msg := customTPMessage(field, r, env.messages)
		if msg == "" {
			msg = defaultTPMessage(r, field)
		}
		return &FieldError{Field: field, Rule: r.display, Message: msg}, nil
	}
	return nil, nil
}

func evalCustomRule(field string, r tpRule, val any, env *evalEnv) (*FieldError, error) {
	ir, ok := env.rules[strings.ToLower(r.name)]
	if !ok {
		return nil, errs.NewError("internal_error",
			fmt.Sprintf("validate: 自定义规则 %q 未在实例注册", r.name))
	}
	if err := env.ctx.Err(); err != nil {
		return nil, err
	}
	err := ir.fn(env.ctx, val, r.arg, env.data)
	if err == nil {
		return nil, nil
	}
	if isRuleSystemError(err) {
		return nil, err
	}
	msg := customTPMessage(field, r, env.messages)
	if msg == "" {
		if s := strings.TrimSpace(err.Error()); s != "" {
			msg = s
		} else {
			msg = defaultTPMessage(r, field)
		}
	}
	return &FieldError{Field: field, Rule: r.display, Message: msg}, nil
}

func tpRulePasses(r tpRule, val any, lookup tpLookup, field string) bool {
	switch r.name {
	case "require":
		return !isEmptyValue(val)
	case "number":
		return isNumberTP(val)
	case "integer":
		return isIntegerTP(val)
	case "float":
		return isFloatTP(val)
	case "boolean":
		return isBooleanTP(val)
	case "email":
		s, ok := scalarString(val)
		if !ok || strings.Contains(s, "..") || len(s) > 254 {
			return false
		}
		local := s
		if i := strings.IndexByte(s, '@'); i >= 0 {
			local = s[:i]
		}
		if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") {
			return false
		}
		return reEmailTP.MatchString(s)
	case "array":
		rv, ok := indirectValue(val)
		if !ok {
			return false
		}
		switch rv.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return true
		default:
			return false
		}
	case "accepted":
		return isAcceptedTP(val)
	case "alpha":
		s, ok := scalarString(val)
		return ok && reAlphaTP.MatchString(s)
	case "alphaNum":
		s, ok := scalarString(val)
		return ok && reAlphaNumTP.MatchString(s)
	case "alphaDash":
		s, ok := scalarString(val)
		return ok && reAlphaDashTP.MatchString(s)
	case "chs":
		s, ok := scalarString(val)
		return ok && reChsTP.MatchString(s)
	case "chsAlpha":
		s, ok := scalarString(val)
		return ok && reChsAlphaTP.MatchString(s)
	case "chsAlphaNum":
		s, ok := scalarString(val)
		return ok && reChsAlphaNumTP.MatchString(s)
	case "chsDash":
		s, ok := scalarString(val)
		return ok && reChsDashTP.MatchString(s)
	case "url":
		s, ok := scalarString(val)
		if !ok || strings.ContainsAny(s, " \t\r\n") {
			return false
		}
		u, err := url.Parse(s)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return false
		}
		return true
	case "ip":
		s, ok := scalarString(val)
		if !ok {
			return false
		}
		ip := net.ParseIP(s)
		if ip == nil {
			return false
		}
		if strings.EqualFold(r.arg, "ipv6") {
			return ip.To4() == nil && ip.To16() != nil
		}
		return ip.To4() != nil
	case "mobile":
		s, ok := scalarString(val)
		return ok && reMobileTP.MatchString(s)
	case "idCard":
		s, ok := scalarString(val)
		return ok && (reIDCard18TP.MatchString(s) || reIDCard15TP.MatchString(s))
	case "zip":
		s, ok := scalarString(val)
		return ok && reZipTP.MatchString(s)
	case "macAddr":
		s, ok := scalarString(val)
		if !ok || !strings.ContainsAny(s, ":-.") {
			return false
		}
		hw, err := net.ParseMAC(s)
		return err == nil && len(hw) == 6
	case "activeUrl":
		return isActiveURLSyntaxTP(val)
	case "in":
		return valueInListTP(val, r.arg)
	case "notIn":
		return !valueInListTP(val, r.arg)
	case "between":
		return valueBetweenTP(val, r.arg, true)
	case "notBetween":
		return valueBetweenTP(val, r.arg, false)
	case "length":
		n, ok := tpValueLen(val)
		if !ok {
			return false
		}
		parts := strings.Split(r.arg, ",")
		if len(parts) == 1 {
			want, err := strconv.Atoi(strings.TrimSpace(parts[0]))
			return err == nil && n == want
		}
		lo, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		hi, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		return err1 == nil && err2 == nil && n >= lo && n <= hi
	case "max":
		n, ok := tpValueLen(val)
		if !ok {
			return false
		}
		lim, err := strconv.Atoi(r.arg)
		return err == nil && n <= lim
	case "min":
		n, ok := tpValueLen(val)
		if !ok {
			return false
		}
		lim, err := strconv.Atoi(r.arg)
		return err == nil && n >= lim
	case "confirm":
		target := confirmTargetTP(field, r.arg)
		tv, ok := lookup(target)
		if !ok {
			return false
		}
		return strictEqual(val, tv)
	case "different":
		tv, ok := lookup(r.arg)
		if !ok {
			return false
		}
		return !looseEqual(val, tv)
	case "eq":
		return looseEqualWithString(val, r.arg)
	case "egt", "gt", "elt", "lt":
		return compareTP(val, r, lookup)
	case "date":
		s, ok := scalarString(val)
		if !ok {
			return false
		}
		_, ok = parseTPDate(s)
		return ok
	case "dateFormat":
		s, ok := scalarString(val)
		if !ok {
			return false
		}
		_, err := time.Parse(r.layout, s)
		return err == nil
	case "regex":
		s, ok := scalarString(val)
		return ok && r.re != nil && r.re.MatchString(s)
	case "after", "before":
		vt, ok := valueAsTimeTP(val)
		if !ok {
			return false
		}
		at, ok := parseTPDate(r.arg)
		if !ok {
			return false
		}
		if r.name == "after" {
			return !vt.Before(at)
		}
		return !vt.After(at)
	case "afterWith", "beforeWith":
		vt, ok := valueAsTimeTP(val)
		if !ok {
			return false
		}
		ov, ok := lookup(r.arg)
		if !ok {
			return false
		}
		ot, ok := valueAsTimeTP(ov)
		if !ok {
			return false
		}
		if r.name == "afterWith" {
			return !vt.Before(ot)
		}
		return !vt.After(ot)
	case "requireIf":
		condField, expected, _ := strings.Cut(r.arg, ",")
		tv, ok := lookup(strings.TrimSpace(condField))
		if !ok {
			return true
		}
		if !looseEqualWithString(tv, expected) {
			return true
		}
		return !isEmptyValue(val)
	case "requireWith":
		tv, ok := lookup(r.arg)
		if !ok || isEmptyValue(tv) {
			return true
		}
		return !isEmptyValue(val)
	}
	return false
}

func isNumberTP(v any) bool {
	rv, ok := indirectValue(v)
	if !ok {
		return false
	}
	switch rv.Kind() {
	case reflect.String:
		s := rv.String()
		if s == "" {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() >= 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && math.Trunc(f) == f
	case reflect.Bool:
		return rv.Bool()
	default:
		return false
	}
}

func isIntegerTP(v any) bool {
	rv, ok := indirectValue(v)
	if !ok {
		return false
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case reflect.String:
		s := strings.TrimSpace(rv.String())
		if s == "" {
			return false
		}
		_, err := strconv.ParseInt(s, 10, 64)
		return err == nil
	default:
		return false
	}
}

func isFloatTP(v any) bool {
	rv, ok := indirectValue(v)
	if !ok {
		return false
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		return !math.IsNaN(f) && !math.IsInf(f, 0)
	case reflect.String:
		s := strings.TrimSpace(rv.String())
		if s == "" {
			return false
		}
		f, err := strconv.ParseFloat(s, 64)
		return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return false
	}
}

func isBooleanTP(v any) bool {
	rv, ok := indirectValue(v)
	if !ok {
		return false
	}
	switch rv.Kind() {
	case reflect.Bool:
		return true
	case reflect.String:
		return rv.String() == "0" || rv.String() == "1"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() == 0 || rv.Int() == 1
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint() == 0 || rv.Uint() == 1
	default:
		return false
	}
}

func isAcceptedTP(v any) bool {
	rv, ok := indirectValue(v)
	if !ok {
		return false
	}
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.String:
		switch rv.String() {
		case "1", "on", "yes":
			return true
		default:
			return false
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() == 1
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint() == 1
	case reflect.Float32, reflect.Float64:
		return rv.Float() == 1
	default:
		return false
	}
}

func isActiveURLSyntaxTP(v any) bool {
	s, ok := scalarString(v)
	if !ok {
		return false
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	host := s
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return false
		}
		host = u.Hostname()
	} else if strings.ContainsAny(s, "/?#@") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
			if !isAlnum && c != '-' {
				return false
			}
		}
	}
	return true
}

func valueInListTP(v any, arg string) bool {
	for _, candidate := range strings.Split(arg, ",") {
		if looseEqualWithString(v, candidate) {
			return true
		}
	}
	return false
}

func valueBetweenTP(v any, arg string, inside bool) bool {
	parts := strings.Split(arg, ",")
	if len(parts) != 2 {
		return false
	}
	lo, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	hi, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil {
		return false
	}
	f, ok := toFloat(v)
	if !ok {
		return false
	}
	in := f >= lo && f <= hi
	if inside {
		return in
	}
	return !in
}

func confirmTargetTP(field, arg string) string {
	if arg != "" {
		return arg
	}
	if idx := strings.Index(field, "_confirm"); idx > 0 {
		return field[:idx]
	}
	if strings.HasSuffix(field, "Confirm") && len(field) > len("Confirm") {
		return field[:len(field)-len("Confirm")]
	}
	return field + "_confirm"
}

func compareTP(val any, r tpRule, lookup tpLookup) bool {
	var operand any
	if _, err := strconv.ParseFloat(strings.TrimSpace(r.arg), 64); err == nil {
		operand = r.arg
	} else {
		v, ok := lookup(r.arg)
		if !ok {
			return false
		}
		operand = v
	}
	var cmp int
	if vf, ok1 := toFloat(val); ok1 {
		if of, ok2 := toFloat(operand); ok2 {
			switch {
			case vf < of:
				cmp = -1
			case vf > of:
				cmp = 1
			default:
				cmp = 0
			}
		} else {
			return false
		}
	} else {
		vs, ok1 := scalarString(val)
		os, ok2 := scalarString(operand)
		if !ok1 || !ok2 {
			return false
		}
		cmp = strings.Compare(vs, os)
	}
	switch r.name {
	case "egt":
		return cmp >= 0
	case "gt":
		return cmp > 0
	case "elt":
		return cmp <= 0
	case "lt":
		return cmp < 0
	}
	return false
}

func valueAsTimeTP(v any) (time.Time, bool) {
	rv, ok := indirectValue(v)
	if !ok {
		return time.Time{}, false
	}
	if t, ok := rv.Interface().(time.Time); ok {
		return t, true
	}
	s, ok := scalarString(rv.Interface())
	if !ok {
		return time.Time{}, false
	}
	return parseTPDate(s)
}

// --- 消息 ---

func customTPMessage(field string, r tpRule, messages map[string]string) string {
	if len(messages) == 0 {
		return ""
	}
	keys := []string{
		field + "." + r.name,
		field + "." + r.display,
		r.name,
		r.display,
	}
	for _, k := range keys {
		if tmpl, ok := messages[k]; ok {
			return applyTPPlaceholders(tmpl, field, r)
		}
	}
	return ""
}

var placeholderRe = regexp.MustCompile(`:[A-Za-z0-9_]+`)

func applyTPPlaceholders(tmpl, field string, r tpRule) string {
	var params []string
	if r.arg != "" {
		params = strings.Split(r.arg, ",")
	}
	return placeholderRe.ReplaceAllStringFunc(tmpl, func(tok string) string {
		switch tok {
		case ":attribute":
			return field
		case ":rule":
			return r.arg
		default:
			if strings.HasPrefix(tok, ":") {
				if idx, err := strconv.Atoi(tok[1:]); err == nil && idx >= 1 && idx <= len(params) {
					return params[idx-1]
				}
			}
			return tok
		}
	})
}

func defaultTPMessage(r tpRule, field string) string {
	switch r.name {
	case "require":
		return field + " 不能为空"
	case "min":
		return fmt.Sprintf("%s 长度不能小于 %s", field, r.arg)
	case "max":
		return fmt.Sprintf("%s 长度不能超过 %s", field, r.arg)
	case "email":
		return field + " 邮箱格式不正确"
	case "url":
		return field + " URL 格式不正确"
	case "in":
		if r.arg == "" {
			return field + " 取值不在允许范围内"
		}
		return fmt.Sprintf("%s 取值必须为 [%s] 之一", field, strings.Join(strings.Split(r.arg, ","), ", "))
	case "notIn":
		return fmt.Sprintf("%s 取值不能为 [%s] 之一", field, strings.Join(strings.Split(r.arg, ","), ", "))
	case "number":
		return field + " 必须为数字"
	case "integer":
		return field + " 必须为整数"
	case "float":
		return field + " 必须为浮点数"
	case "boolean":
		return field + " 必须为布尔值"
	case "array":
		return field + " 必须为数组"
	case "accepted":
		return field + " 必须为接受状态"
	case "alpha":
		return field + " 只能包含字母"
	case "alphaNum":
		return field + " 只能包含字母和数字"
	case "alphaDash":
		return field + " 只能包含字母、数字、下划线和短横线"
	case "chs":
		return field + " 只能包含中文"
	case "chsAlpha":
		return field + " 只能包含中文和字母"
	case "chsAlphaNum":
		return field + " 只能包含中文、字母和数字"
	case "chsDash":
		return field + " 只能包含中文、字母、数字、下划线和短横线"
	case "ip":
		return field + " IP 地址格式不正确"
	case "mobile":
		return field + " 手机号格式不正确"
	case "idCard":
		return field + " 身份证号格式不正确"
	case "zip":
		return field + " 邮编格式不正确"
	case "macAddr":
		return field + " MAC 地址格式不正确"
	case "activeUrl":
		return field + " 域名格式不正确"
	case "between":
		return fmt.Sprintf("%s 必须在 %s 之间", field, r.arg)
	case "notBetween":
		return fmt.Sprintf("%s 不能在 %s 之间", field, r.arg)
	case "length":
		return fmt.Sprintf("%s 长度必须为 %s", field, r.arg)
	case "confirm":
		return field + " 两次输入不一致"
	case "different":
		return fmt.Sprintf("%s 不能与 %s 相同", field, r.arg)
	case "eq":
		return fmt.Sprintf("%s 必须等于 %s", field, r.arg)
	case "egt":
		return fmt.Sprintf("%s 必须大于等于 %s", field, r.arg)
	case "gt":
		return fmt.Sprintf("%s 必须大于 %s", field, r.arg)
	case "elt":
		return fmt.Sprintf("%s 必须小于等于 %s", field, r.arg)
	case "lt":
		return fmt.Sprintf("%s 必须小于 %s", field, r.arg)
	case "date":
		return field + " 日期格式不正确"
	case "dateFormat":
		return fmt.Sprintf("%s 日期格式必须为 %s", field, r.arg)
	case "regex":
		return field + " 格式不符合规则"
	case "after":
		return fmt.Sprintf("%s 不能早于 %s", field, r.arg)
	case "before":
		return fmt.Sprintf("%s 不能晚于 %s", field, r.arg)
	case "afterWith":
		return fmt.Sprintf("%s 不能早于 %s", field, r.arg)
	case "beforeWith":
		return fmt.Sprintf("%s 不能晚于 %s", field, r.arg)
	case "requireIf":
		return field + " 不能为空"
	case "requireWith":
		return field + " 不能为空"
	default:
		if r.arg != "" {
			return fmt.Sprintf("%s 校验失败(%s)", field, r.arg)
		}
		return field + " 校验失败"
	}
}

var (
	reEmailTP       = regexp.MustCompile("^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+$")
	reAlphaTP       = regexp.MustCompile(`^[A-Za-z]+$`)
	reAlphaNumTP    = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	reAlphaDashTP   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	reChsTP         = regexp.MustCompile(`^[\x{4e00}-\x{9fa5}]+$`)
	reChsAlphaTP    = regexp.MustCompile(`^[\x{4e00}-\x{9fa5}A-Za-z]+$`)
	reChsAlphaNumTP = regexp.MustCompile(`^[\x{4e00}-\x{9fa5}A-Za-z0-9]+$`)
	reChsDashTP     = regexp.MustCompile(`^[\x{4e00}-\x{9fa5}A-Za-z0-9_-]+$`)
	reMobileTP      = regexp.MustCompile(`^1[3-9]\d{9}$`)
	reIDCard18TP    = regexp.MustCompile(`^[1-9]\d{5}(18|19|[23]\d)\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])\d{3}[\dXx]$`)
	reIDCard15TP    = regexp.MustCompile(`^[1-9]\d{5}\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])\d{3}$`)
	reZipTP         = regexp.MustCompile(`^\d{6}$`)
)
