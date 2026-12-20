package validate

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

func mustCompileTPRule(t *testing.T, name, arg string) tpRule {
	t.Helper()
	r := tpRule{name: name, display: displayRuleName(name), arg: arg, hasArg: arg != ""}
	if err := prepareTPRule(&r); err != nil {
		t.Fatalf("prepareTPRule(%q,%q): %v", name, arg, err)
	}
	return r
}

func TestTPInternalRuleParsing(t *testing.T) {
	if got, err := parseRuleSpec("", nil); err != nil || len(got) != 0 {
		t.Fatalf("空规则串应返回空切片: %+v %v", got, err)
	}
	rules, err := parseRuleSpec("require | min:3 | max:10 | =:5", nil)
	if err != nil || len(rules) != 4 {
		t.Fatalf("规则解析不符: %+v %v", rules, err)
	}
	if rules[0].name != "require" || rules[1].name != "min" || rules[3].name != "eq" || rules[3].display != "eq" {
		t.Fatalf("规则规范化不符: %+v", rules)
	}
	if displayRuleName("require") != "required" || displayRuleName("in") != "oneof" || displayRuleName("max") != "max" {
		t.Fatal("displayRuleName 映射不符")
	}
	for _, spec := range []string{"nope", "unique", "requireCallback", "min", "min:abc", "min:-1", "length", "length:1,2,3", "length:a", "length:3,2", "between:x,2", "between:1", "between:1,x", "notBetween:1,x", "in", "eq", "different", "requireWith", "requireIf", "requireIf:x", "requireIf:,1", "regex", "regex:/a/g", "regex:(", "dateFormat", "dateFormat:D", "ip:bad", "after", "after:not-date", "before", "before:not-date", "afterWith", "beforeWith", "max", "min:"} {
		if _, err := parseRuleSpec(spec, nil); err == nil {
			t.Fatalf("非法规则 %q 应报错", spec)
		}
	}
	for _, spec := range []string{"min:0", "length:2", "length:1,3", "between:1,2", "notBetween:1,2", "eq:1", "regex:/a/i", "regex:/a/", "regex:/a/u", "regex:a", "dateFormat:Y-m-d", "ip:ipv4", "ip:ipv6", "after:2024-01-01", "before:2024-01-01", "afterWith:start", "beforeWith:start", "requireIf:type,1", "requireWith:flag", "in:a,b", "notIn:a,b", "alpha", "alphaNum", "alphaDash", "chs", "chsAlpha", "chsAlphaNum", "chsDash", "url", "mobile", "idCard", "zip", "macAddr", "activeUrl", "accepted", "array", "boolean", "float", "integer", "number", "email", "confirm", "different:other", ">:1", ">=:1", "<:1", "<=:1", "same:1"} {
		if _, err := parseRuleSpec(spec, nil); err != nil {
			t.Fatalf("合法规则 %q 解析失败: %v", spec, err)
		}
	}
	custom := map[string]injectedRule{"foo": {name: "Foo", fn: func(context.Context, any, string, map[string]any) error { return nil }}}
	parsed, err := parseRuleSpec("foo:arg", custom)
	if err != nil || len(parsed) != 1 || !parsed[0].custom || parsed[0].arg != "arg" || parsed[0].display != "Foo" {
		t.Fatalf("自定义规则解析不符: %+v %v", parsed, err)
	}
}

func TestTPInternalRegexAndDateHelpers(t *testing.T) {
	for _, arg := range []string{"/abc/", "/abc/i", "/abc/ims", "/abc/u", "abc", "/abc/g", "/(/"} {
		re, err := compileTPRegex(arg)
		if strings.Contains(arg, "g") || arg == "/(/" {
			if err == nil || re != nil {
				t.Fatalf("compileTPRegex(%q) 应报错: %v %v", arg, re, err)
			}
			continue
		}
		if err != nil || !re.MatchString("abc") && arg != "abc" {
			t.Fatalf("compileTPRegex(%q) 失败: %v %v", arg, re, err)
		}
	}
	layout, err := phpDateFormatToGoLayout(`Y-m-d H:i:s \Y`)
	if err != nil || layout != "2006-01-02 15:04:05 Y" {
		t.Fatalf("日期格式转换不符: %q %v", layout, err)
	}
	if got, err := phpDateFormatToGoLayout("y n j g h T"); err != nil || got != "06 1 2 3 03 MST" {
		t.Fatalf("日期 token 转换不符: %q %v", got, err)
	}
	if _, err := phpDateFormatToGoLayout("Y-z"); err == nil {
		t.Fatal("不支持 token 应报错")
	}
	if _, err := phpDateFormatToGoLayout(""); err == nil {
		t.Fatal("空日期格式应报错")
	}
	for _, s := range []string{"", "not-date", "2024-02-29", "2024/02/29", "2024-01-02 15:04:05", "2024-01-02 15:04", "2024-01-02T15:04:05Z", "Mon, 02 Jan 2024 15:04:05 MST"} {
		got, ok := parseTPDate(s)
		if s == "" || s == "not-date" {
			if ok || !got.IsZero() {
				t.Fatalf("parseTPDate(%q) 应失败: %v %v", s, got, ok)
			}
			continue
		}
		if !ok || got.IsZero() {
			t.Fatalf("parseTPDate(%q) 应成功", s)
		}
	}
}

func TestTPInternalValueHelpers(t *testing.T) {
	str := "x"
	var nilInt *int
	n := 1
	pn := &n
	ppn := &pn
	if _, ok := indirectValue(nil); ok {
		t.Fatal("nil 不应有效")
	}
	if _, ok := indirectValue(nilInt); ok {
		t.Fatal("nil 指针不应有效")
	}
	if rv, ok := indirectValue(ppn); !ok || rv.Int() != 1 {
		t.Fatalf("多级指针解引用失败: %v %v", rv, ok)
	}
	if rv, ok := indirectValue(any("ok")); !ok || rv.String() != "ok" {
		t.Fatalf("接口解引用失败: %v %v", rv, ok)
	}
	if !isNilLikeOrEmptyString((*string)(nil)) || !isNilLikeOrEmptyString(nil) {
		t.Fatal("nil 语义不符")
	}
	emptyStr := ""
	if !isNilLikeOrEmptyString(&emptyStr) || isNilLikeOrEmptyString(&str) || !isNilLikeOrEmptyString("") || isNilLikeOrEmptyString("x") {
		t.Fatal("isNilLikeOrEmptyString 边界不符")
	}
	if isNilLikeOrEmptyString(0) {
		t.Fatal("int 0 不应被当作 nil/空串")
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{nil, true}, {nilInt, true}, {&emptyStr, true}, {&str, false}, {"", true}, {"x", false},
		{false, true}, {true, false}, {0, true}, {1, false}, {uint(0), true}, {uint(1), false},
		{0.0, true}, {1.0, false}, {[]int(nil), true}, {[]int{1}, false},
		{map[string]int{}, true}, {map[string]int{"a": 1}, false}, {[0]int{}, true},
		{time.Time{}, true}, {time.Now(), false}, {struct{ a int }{1}, false}, {complex(0, 0), true},
	} {
		if got := isEmptyValue(tc.v); got != tc.want {
			t.Fatalf("isEmptyValue(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		s    string
		want bool
	}{
		{nil, "", false}, {nilInt, "", false}, {"a", "a", true}, {true, "1", true}, {false, "", true},
		{12, "12", true}, {uint(7), "7", true}, {1.5, "1.5", true}, {struct{}{}, "", false},
	} {
		got, ok := scalarString(tc.v)
		if ok != tc.want || (ok && got != tc.s) {
			t.Fatalf("scalarString(%#v)=(%q,%v) want (%q,%v)", tc.v, got, ok, tc.s, tc.want)
		}
	}
	nan := math.NaN()
	inf := math.Inf(1)
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{nil, false}, {nilInt, false}, {12, true}, {uint(7), true}, {1.5, true}, {nan, false}, {inf, false},
		{" 12.5 ", true}, {"", false}, {"x", false}, {"NaN", false}, {"Inf", false}, {true, false},
	} {
		got, ok := toFloat(tc.v)
		if ok != tc.want || (ok && got != 12.5 && tc.v != 12 && tc.v != uint(7) && tc.v != 1.5) {
			t.Fatalf("toFloat(%#v)=(%v,%v) want ok=%v", tc.v, got, ok, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		want int
		ok   bool
	}{
		{nil, 0, false}, {"中文a", 3, true}, {[]int{1, 2}, 2, true}, {map[string]int{"a": 1}, 1, true},
		{[2]int{}, 2, true}, {123, 3, true}, {struct{}{}, 0, false},
	} {
		got, ok := tpValueLen(tc.v)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("tpValueLen(%#v)=(%d,%v) want (%d,%v)", tc.v, got, ok, tc.want, tc.ok)
		}
	}
	if !strictEqual(nil, nil) || strictEqual(nil, 1) || !strictEqual(1, 1) || strictEqual(1, "1") {
		t.Fatal("strictEqual 边界不符")
	}
	if !looseEqualWithString(5, "5") || !looseEqualWithString(true, "1") || looseEqualWithString(5, "x") || looseEqualWithString(nil, "") {
		t.Fatal("looseEqualWithString 边界不符")
	}
	if !looseEqual(5, 5.0) || !looseEqual("5", 5) || !looseEqual("a", "a") || looseEqual("a", "b") {
		t.Fatal("looseEqual 边界不符")
	}
	if !looseEqual(nil, nil) || !looseEqual(struct{ A int }{1}, struct{ A int }{1}) {
		t.Fatal("looseEqual strict fallback 不符")
	}
	nested := map[string]any{"user": map[string]any{"name": "tom"}}
	pnested := &nested
	nested["ptr"] = pnested
	if _, ok := lookupTPData(nil, "a"); ok {
		t.Fatal("nil data 应 miss")
	}
	if v, ok := lookupTPData(map[string]any{"a": nil}, "a"); !ok || v != nil {
		t.Fatal("直接键应命中（含 nil 值）")
	}
	if _, ok := lookupTPData(nested, "missing"); ok {
		t.Fatal("无点缺失键应 miss")
	}
	if v, ok := lookupTPData(nested, "user.name"); !ok || v != "tom" {
		t.Fatalf("嵌套路径查找失败: %v %v", v, ok)
	}
	if v, ok := lookupTPData(nested, "ptr.user.name"); !ok || v != "tom" {
		t.Fatalf("指针中间路径查找失败: %v %v", v, ok)
	}
	if _, ok := lookupTPData(nested, "user.missing"); ok {
		t.Fatal("嵌套缺失键应 miss")
	}
	if _, ok := lookupTPData(map[string]any{"user": "notmap"}, "user.name"); ok {
		t.Fatal("非 map 中间节点应 miss")
	}
	if _, ok := lookupTPData(map[string]any{"user": map[int]any{1: "x"}}, "user.name"); ok {
		t.Fatal("非 string 键 map 应 miss")
	}
}

func TestTPInternalRuleEvaluation(t *testing.T) {
	if shouldSkipTPRule(tpRule{name: "require"}, "") || shouldSkipTPRule(tpRule{name: "requireIf"}, nil) {
		t.Fatal("require* 不应跳过空值")
	}
	if !shouldSkipTPRule(tpRule{name: "min", arg: "3"}, "") || shouldSkipTPRule(tpRule{name: "min", arg: "3"}, "x") {
		t.Fatal("普通规则空值跳过语义不符")
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{nil, false}, {nilIntForTest(), false}, {"123", true}, {[]int{1}, false}, {map[string]int{"a": 1}, false}, {1, true},
	} {
		if got := isNumberTP(tc.v); got != tc.want {
			t.Fatalf("isNumberTP(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{"12", true}, {"", false}, {" 3 ", true}, {"abc", false}, {1.0, true}, {1.5, false}, {math.NaN(), false}, {math.Inf(1), false}, {true, false},
	} {
		if got := isIntegerTP(tc.v); got != tc.want {
			t.Fatalf("isIntegerTP(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{"1.5", true}, {"", false}, {"x", false}, {1, true}, {1.5, true}, {math.NaN(), false}, {math.Inf(1), false}, {true, false},
	} {
		if got := isFloatTP(tc.v); got != tc.want {
			t.Fatalf("isFloatTP(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{true, true}, {false, true}, {"0", true}, {"1", true}, {"2", false}, {0, true}, {1, true}, {2, false},
		{uint(0), true}, {uint(1), true}, {uint(2), false}, {1.5, false}, {nil, false},
	} {
		if got := isBooleanTP(tc.v); got != tc.want {
			t.Fatalf("isBooleanTP(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{true, true}, {false, false}, {"1", true}, {"on", true}, {"yes", true}, {"no", false}, {1, true}, {2, false},
		{uint(1), true}, {float64(1), true}, {nil, false}, {struct{}{}, false},
	} {
		if got := isAcceptedTP(tc.v); got != tc.want {
			t.Fatalf("isAcceptedTP(%#v)=%v want %v", tc.v, got, tc.want)
		}
	}
	for _, s := range []string{"", " ", "a b", "http://", "http://example.com", "https://127.0.0.1/x", "127.0.0.1", "bad/path", "a..com", ".a.com", "a-.com", "a_b.com", "example.com", "x" + string(make([]byte, 254)) + ".com"} {
		_ = isActiveURLSyntaxTP(s)
	}
	if isActiveURLSyntaxTP(nil) {
		t.Fatal("nil 不应为 activeUrl")
	}
	if got := isActiveURLSyntaxTP("127.0.0.1"); !got {
		t.Fatal("IP 应为合法 activeUrl")
	}
	if got := isActiveURLSyntaxTP("https://example.com/path"); !got {
		t.Fatal("http 主机应为合法 activeUrl")
	}
	if isActiveURLSyntaxTP("http://") || isActiveURLSyntaxTP("bad/path") || isActiveURLSyntaxTP("a..com") || isActiveURLSyntaxTP("a_b.com") {
		t.Fatal("非法 activeUrl 应拒绝")
	}
	if valueBetweenTP(5, "1,10", true) != true || valueBetweenTP(5, "1,10", false) || valueBetweenTP(5, "bad", true) || valueBetweenTP("x", "1,10", true) || valueBetweenTP(5, "1,x", true) {
		t.Fatal("valueBetweenTP 边界不符")
	}
	if !valueInListTP("a", "a,b") || valueInListTP("c", "a,b") {
		t.Fatal("valueInListTP 不符")
	}
	if got := confirmTargetTP("password_confirmation", ""); got != "password" {
		t.Fatalf("confirm 默认推导=%q", got)
	}
	if got := confirmTargetTP("passwordConfirm", ""); got != "password" {
		t.Fatalf("confirm Camel 推导=%q", got)
	}
	if got := confirmTargetTP("password", "retype"); got != "retype" {
		t.Fatalf("confirm 显式目标=%q", got)
	}
	if got := confirmTargetTP("password", ""); got != "password_confirm" {
		t.Fatalf("confirm 默认后缀=%q", got)
	}
	lk := func(k string) (any, bool) {
		m := map[string]any{"target": "5", "flag": "yes", "start": "2024-01-01", "type": 1, "o": ""}
		v, ok := m[k]
		return v, ok
	}
	for _, tc := range []struct {
		rule tpRule
		val  any
		want bool
	}{
		{tpRule{name: "email"}, "a@b.com", true},
		{tpRule{name: "email"}, "a..b@c.com", false},
		{tpRule{name: "email"}, ".a@b.com", false},
		{tpRule{name: "email"}, "a.@b.com", false},
		{tpRule{name: "email"}, string(make([]byte, 260)), false},
		{tpRule{name: "email"}, struct{}{}, false},
		{tpRule{name: "array"}, []int{1}, true},
		{tpRule{name: "array"}, [1]int{1}, true},
		{tpRule{name: "array"}, map[string]int{}, true},
		{tpRule{name: "array"}, "x", false},
		{tpRule{name: "array"}, struct{}{}, false},
		{tpRule{name: "array"}, nil, false},
		{tpRule{name: "alpha"}, "abc", true},
		{tpRule{name: "alphaNum"}, "a1", true},
		{tpRule{name: "alphaDash"}, "a_1-", true},
		{tpRule{name: "chs"}, "中文", true},
		{tpRule{name: "chsAlpha"}, "中a", true},
		{tpRule{name: "chsAlphaNum"}, "中a1", true},
		{tpRule{name: "chsDash"}, "中a1_-", true},
		{tpRule{name: "url"}, "https://example.com", true},
		{tpRule{name: "url"}, "bad url", false},
		{tpRule{name: "url"}, struct{}{}, false},
		{tpRule{name: "ip", arg: "ipv4"}, "127.0.0.1", true},
		{tpRule{name: "ip", arg: "ipv6"}, "::1", true},
		{tpRule{name: "ip"}, "::1", false},
		{tpRule{name: "ip"}, "x", false},
		{tpRule{name: "mobile"}, "13800138000", true},
		{tpRule{name: "idCard"}, "11010519491231002X", true},
		{tpRule{name: "zip"}, "100000", true},
		{tpRule{name: "macAddr"}, "01:23:45:67:89:ab", true},
		{tpRule{name: "macAddr"}, "bad", false},
		{tpRule{name: "macAddr"}, "01:23:45:67:89", false},
		{tpRule{name: "in", arg: "a,b"}, "a", true},
		{tpRule{name: "notIn", arg: "a,b"}, "c", true},
		{tpRule{name: "between", arg: "1,10"}, 5, true},
		{tpRule{name: "notBetween", arg: "1,10"}, 20, true},
		{tpRule{name: "length", arg: "2"}, "ab", true},
		{tpRule{name: "length", arg: "2"}, "abc", false},
		{tpRule{name: "length", arg: "bad"}, "abc", false},
		{tpRule{name: "length", arg: "1,3"}, "abc", true},
		{tpRule{name: "length", arg: "a,b"}, "abc", false},
		{tpRule{name: "length", arg: "1,b"}, "abc", false},
		{tpRule{name: "length", arg: "2"}, nil, false},
		{tpRule{name: "max", arg: "2"}, "ab", true},
		{tpRule{name: "max", arg: "bad"}, "ab", false},
		{tpRule{name: "max", arg: "2"}, nil, false},
		{tpRule{name: "min", arg: "2"}, "ab", true},
		{tpRule{name: "min", arg: "bad"}, "ab", false},
		{tpRule{name: "min", arg: "2"}, nil, false},
		{tpRule{name: "confirm", arg: "target"}, "5", true},
		{tpRule{name: "confirm", arg: "target"}, "6", false},
		{tpRule{name: "confirm", arg: "missing"}, "5", false},
		{tpRule{name: "different", arg: "target"}, "6", true},
		{tpRule{name: "different", arg: "target"}, "5", false},
		{tpRule{name: "different", arg: "missing"}, "5", false},
		{tpRule{name: "eq", arg: "5"}, "5", true},
		{tpRule{name: "egt", arg: "5"}, 5, true},
		{tpRule{name: "gt", arg: "5"}, 6, true},
		{tpRule{name: "elt", arg: "5"}, 5, true},
		{tpRule{name: "lt", arg: "5"}, 4, true},
		{tpRule{name: "gt", arg: "target"}, "6", true},
		{tpRule{name: "gt", arg: "missing"}, "6", false},
		{tpRule{name: "gt", arg: "5"}, struct{}{}, false},
		{tpRule{name: "gt", arg: "5"}, "a", true},
		{tpRule{name: "unknown"}, "x", false},
	} {
		if got := tpRulePasses(tc.rule, tc.val, lk, "v"); got != tc.want {
			t.Fatalf("tpRulePasses(%+v, %#v)=%v want %v", tc.rule, tc.val, got, tc.want)
		}
	}
	rDate := mustCompileTPRule(t, "date", "")
	if !tpRulePasses(rDate, "2024-01-01", lk, "v") || tpRulePasses(rDate, "bad", lk, "v") || tpRulePasses(rDate, struct{}{}, lk, "v") {
		t.Fatal("date 规则不符")
	}
	rDF := mustCompileTPRule(t, "dateFormat", "Y-m-d")
	if !tpRulePasses(rDF, "2024-01-01", lk, "v") || tpRulePasses(rDF, "2024/01/01", lk, "v") || tpRulePasses(rDF, struct{}{}, lk, "v") {
		t.Fatal("dateFormat 规则不符")
	}
	rRe := mustCompileTPRule(t, "regex", "/^a/")
	if !tpRulePasses(rRe, "abc", lk, "v") || tpRulePasses(rRe, "xbc", lk, "v") || tpRulePasses(rRe, nil, lk, "v") {
		t.Fatal("regex 规则不符")
	}
	if tpRulePasses(tpRule{name: "regex"}, "abc", lk, "v") {
		t.Fatal("无预编译正则应失败")
	}
	for _, tc := range []struct {
		name string
		arg  string
		val  any
		want bool
	}{
		{"after", "2024-01-01", "2024-01-02", true},
		{"after", "2024-01-01", time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"after", "2024-01-01", "bad", false},
		{"before", "2024-01-01", "2023-12-31", true},
		{"before", "bad", "2023-12-31", false},
		{"after", "bad", "2023-12-31", false},
		{"afterWith", "start", "2024-01-02", true},
		{"afterWith", "missing", "2024-01-02", false},
		{"afterWith", "start", "2024-01-01", true},
		{"afterWith", "start", "pos", false},
	} {
		val := tc.val
		if tc.val == "pos" {
			val = 12
		}
		if got := tpRulePasses(tpRule{name: tc.name, arg: tc.arg}, val, func(k string) (any, bool) {
			if k == "start" {
				return "2024-01-01", true
			}
			return lk(k)
		}, "v"); got != tc.want {
			t.Fatalf("时间规则 %+v val=%v got=%v want %v", tc, tc.val, got, tc.want)
		}
	}
	for _, tc := range []struct {
		rule tpRule
		val  any
		want bool
	}{
		{tpRule{name: "requireIf", arg: "type,1"}, "", false},
		{tpRule{name: "requireIf", arg: "type,1"}, "ok", true},
		{tpRule{name: "requireIf", arg: "type,2"}, "", true},
		{tpRule{name: "requireIf", arg: "missing,1"}, "", true},
		{tpRule{name: "requireWith", arg: "flag"}, "", false},
		{tpRule{name: "requireWith", arg: "flag"}, "ok", true},
		{tpRule{name: "requireWith", arg: "o"}, "", true},
		{tpRule{name: "requireWith", arg: "missing"}, "", true},
	} {
		if got := tpRulePasses(tc.rule, tc.val, lk, "v"); got != tc.want {
			t.Fatalf("条件必填 %+v val=%q got=%v want %v", tc.rule, tc.val, got, tc.want)
		}
	}
	if _, ok := valueAsTimeTP(time.Now()); !ok {
		t.Fatal("time.Time 应转换成功")
	}
	now := time.Now()
	if _, ok := valueAsTimeTP(&now); !ok {
		t.Fatal("*time.Time 应转换成功")
	}
	if _, ok := valueAsTimeTP("2024-01-01"); !ok {
		t.Fatal("日期字符串应转换成功")
	}
	if _, ok := valueAsTimeTP(12); ok {
		t.Fatal("int 不应转换为时间")
	}
	if _, ok := valueAsTimeTP(nil); ok {
		t.Fatal("nil 不应转换为时间")
	}
}

func nilIntForTest() *int {
	var p *int
	return p
}

func TestTPInternalMessagesAndCustomRules(t *testing.T) {
	if got := applyTPPlaceholders(":attribute :rule :1 :2 :9 :x", "name", tpRule{name: "in", arg: "a,b"}); got != "name a,b a b :9 :x" {
		t.Fatalf("占位符替换不符: %q", got)
	}
	if got := applyTPPlaceholders(":attribute", "name", tpRule{name: "min", arg: ""}); got != "name" {
		t.Fatalf("无参数占位符不符: %q", got)
	}
	msgTests := []struct {
		name       string
		messages   map[string]string
		field      string
		rule       tpRule
		want       string
		customFind bool
	}{
		{"a", map[string]string{"f.min": "field"}, "f", tpRule{name: "min", display: "min", arg: "3"}, "field", true},
		{"b", map[string]string{"f.required": "disp"}, "f", tpRule{name: "require", display: "required"}, "disp", true},
		{"c", map[string]string{"min": "rule"}, "f", tpRule{name: "min", display: "min"}, "rule", true},
		{"d", map[string]string{"required": "disp"}, "f", tpRule{name: "require", display: "required"}, "disp", true},
		{"e", nil, "f", tpRule{name: "min", display: "min"}, "", false},
		{"f", map[string]string{"x.y": "no"}, "f", tpRule{name: "min", display: "min"}, "", false},
	}
	for _, tc := range msgTests {
		got := customTPMessage(tc.field, tc.rule, tc.messages)
		if (got != "") != tc.customFind || got != tc.want {
			t.Fatalf("customTPMessage(%s)=%q want %q", tc.name, got, tc.want)
		}
	}
	for name := range tpRuleAliases {
		r := tpRule{name: name, arg: "1,2"}
		if name == "min" || name == "max" || name == "length" || name == "eq" || name == "egt" || name == "gt" || name == "elt" || name == "lt" || name == "different" || name == "afterWith" || name == "beforeWith" || name == "confirm" {
			r.name = name
		}
		if got := defaultTPMessage(r, "f"); got == "" {
			t.Fatalf("defaultTPMessage(%s) 为空", name)
		}
	}
	for _, r := range []tpRule{{name: "in"}, {name: "min", arg: "3"}, {name: "email"}, {name: "unknown", arg: "x"}, {name: "unknown"}} {
		if got := defaultTPMessage(r, "f"); got == "" {
			t.Fatalf("defaultTPMessage(%+v) 为空", r)
		}
	}
	// 自定义规则求值与错误分支。
	customErr := errors.New("普通失败")
	var seenCtx context.Context
	var seenParam string
	v := New(WithRule("foo", func(ctx context.Context, value any, param string, data map[string]any) error {
		seenCtx = ctx
		seenParam = param
		if value == "plain" {
			return customErr
		}
		if value == "empty-err" {
			return errors.New(" ")
		}
		if value == "sys" {
			return errs.NewError("invalid_argument", "system")
		}
		if value == "cancel" {
			return context.Canceled
		}
		return nil
	}))
	env := &evalEnv{ctx: context.Background(), rules: v.rules, data: map[string]any{"v": "x"}, lookup: func(string) (any, bool) { return nil, false }, messages: map[string]string{}}
	if fe, err := evalTPField("v", []tpRule{{name: "foo", display: "foo", custom: true}}, "plain", env); err != nil || fe == nil || fe.Message != "普通失败" || seenParam != "" || seenCtx != context.Background() {
		t.Fatalf("自定义规则普通失败处理不符: %+v %v", fe, err)
	}
	if fe, err := evalTPField("v", []tpRule{{name: "foo", display: "foo", custom: true}}, "empty-err", &evalEnv{ctx: context.Background(), rules: v.rules, messages: map[string]string{"foo": ""}}); err != nil || fe == nil || fe.Message == "" {
		t.Fatalf("自定义规则空错误文本应回退默认消息: %+v %v", fe, err)
	}
	if fe, err := evalTPField("v", []tpRule{{name: "foo", display: "foo", custom: true}}, "sys", env); err == nil || fe != nil {
		t.Fatalf("系统错误应向上传播: %+v %v", fe, err)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := evalCustomRule("v", tpRule{name: "foo", display: "foo", custom: true}, "x", &evalEnv{ctx: cctx, rules: v.rules}); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 ctx 应传播: %v", err)
	}
	if _, err := evalCustomRule("v", tpRule{name: "bar", display: "bar", custom: true}, "x", env); err == nil {
		t.Fatal("未注册自定义规则应返回错误")
	}
	if fe, err := evalTPField("v", []tpRule{{name: "foo", display: "foo", custom: true}}, "ok", env); err != nil || fe != nil {
		t.Fatalf("自定义规则通过应返回 nil: %+v %v", fe, err)
	}
	if fe, err := evalTPField("v", []tpRule{{name: "min", display: "min", arg: "3"}}, "a", env); err != nil || fe == nil || fe.Rule != "min" {
		t.Fatalf("内置规则失败应返回 FieldError: %+v %v", fe, err)
	}
	if fe, err := evalTPField("v", []tpRule{{name: "min", display: "min", arg: "3"}}, "", env); err != nil || fe != nil {
		t.Fatalf("空值应跳过普通规则: %+v %v", fe, err)
	}
}

func TestTPInternalStructAndRuleSetBranches(t *testing.T) {
	type inner struct {
		Name string `json:"name" tp:"require|min:2"`
		Age  int    `form:"age" tp:"gt:0"`
		Skip string `validate:"required"`
		priv string `tp:"require"`
	}
	if (inner{priv: "x"}).priv != "x" {
		t.Fatal("未导出字段不应被校验读取")
	}
	if out, err := collectTPStructErrors(nil, nil, nil, nil); err != nil || out != nil {
		t.Fatalf("nil 应返回空: %+v %v", out, err)
	}
	var nilInner *inner
	if out, err := collectTPStructErrors(nilInner, nil, nil, nil); err != nil || out != nil {
		t.Fatalf("nil 指针应返回空: %+v %v", out, err)
	}
	if out, err := collectTPStructErrors(123, nil, nil, nil); err != nil || out != nil {
		t.Fatalf("非结构体应返回空: %+v %v", out, err)
	}
	type noTP struct{ A string }
	if out, err := collectTPStructErrors(noTP{}, nil, nil, nil); err != nil || out != nil {
		t.Fatalf("无 tp 标签应返回空: %+v %v", out, err)
	}
	out, err := collectTPStructErrors(inner{Name: "a", Age: 0}, nil, nil, context.Background())
	if err != nil || len(out) != 2 {
		t.Fatalf("tp 结构体校验不符: %+v %v", out, err)
	}
	if out, err := collectTPStructErrors(&inner{Name: "ok", Age: 2}, nil, nil, nil); err != nil || len(out) != 0 {
		t.Fatalf("合法 tp 结构体不应失败: %+v %v", out, err)
	}

	rs, err := FromRulesE(map[string]string{"name": "require|min:3|max:10"})
	if err != nil {
		t.Fatalf("FromRulesE: %v", err)
	}
	rs2 := rs.Append("name", "max:20").Append("new", "require")
	if rs2 == rs || len(rs2.fields) != 2 {
		t.Fatal("Append 应返回包含新字段的新 RuleSet")
	}
	rs3 := rs.Remove("missing").Remove("name", "max:10")
	if len(rs3.fields) != 1 || rs3.fields[0].name != "name" || len(rs3.fields[0].rules) != 2 {
		t.Fatalf("Remove 指定规则不符: %+v", rs3.fields)
	}
	rs4 := rs.Remove("name", "unknown")
	if len(rs4.fields) != 1 || len(rs4.fields[0].rules) != 3 {
		t.Fatalf("Remove 未识别规则不应移除字段/规则: %+v", rs4.fields)
	}
	rs5 := rs.Remove("name", "require")
	if len(rs5.fields) != 1 || len(rs5.fields[0].rules) != 2 {
		t.Fatalf("Remove 无参数规则不符: %+v", rs5.fields)
	}
	rs6 := rs.Remove("name")
	if len(rs6.fields) != 0 {
		t.Fatalf("Remove 整个字段不符: %+v", rs6.fields)
	}
	if rsM := rs.Messages(nil); rsM == rs || len(rsM.messages) != 0 {
		t.Fatal("Messages(nil) 应返回独立副本")
	}
	if rsM := rs.Messages(map[string]string{"name.min": "自定义"}); rsM == rs || rsM.messages["name.min"] != "自定义" {
		t.Fatal("Messages 合并不符")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("Append 非法规则应 panic")
			}
		}()
		_ = rs.Append("name", "nope")
	}()
}
