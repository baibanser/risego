package validate_test

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/validate"
)

func mustRules(t *testing.T, rules map[string]string) *validate.RuleSet {
	t.Helper()
	rs, err := validate.FromRulesE(rules)
	if err != nil {
		t.Fatalf("FromRulesE(%v): %v", rules, err)
	}
	return rs
}

func validateTP(t *testing.T, rule string, value any, data map[string]any, wantErr bool) *validate.Errors {
	t.Helper()
	if data == nil {
		data = map[string]any{}
	}
	data["v"] = value
	err := mustRules(t, map[string]string{"v": rule}).ValidateMap(data)
	if wantErr {
		var ve *validate.Errors
		if !errors.As(err, &ve) {
			t.Fatalf("rule %q value %#v: 期望 *validate.Errors，实际 %T %v", rule, value, err, err)
		}
		return ve
	}
	if err != nil {
		t.Fatalf("rule %q value %#v: 不应失败: %+v", rule, value, err)
	}
	return nil
}

func TestTPRuleTableP0(t *testing.T) {
	cases := []struct {
		rule string
		val  any
		pass bool
	}{
		// require / required
		{"require", "", false}, {"require", "0", true}, {"require", 0, false}, {"require", true, true},
		{"required", "x", true}, {"require", []string{}, false}, {"require", []string{"a"}, true},
		// number / integer / float / boolean / accepted / array
		{"number", "123", true}, {"number", "01", true}, {"number", "1.5", false}, {"number", -1, false}, {"number", 0, true},
		{"integer", "-12", true}, {"integer", "1.5", false}, {"integer", 3, true}, {"integer", "abc", false},
		{"float", "1.5", true}, {"float", "1e3", true}, {"float", "abc", false}, {"float", 2, true},
		{"boolean", "1", true}, {"boolean", "0", true}, {"boolean", "true", false}, {"boolean", 2, false}, {"boolean", true, true},
		{"accepted", "1", true}, {"accepted", "on", true}, {"accepted", "yes", true}, {"accepted", "0", false}, {"accepted", false, false},
		{"array", []string{}, true}, {"array", []int{1}, true}, {"array", "x", false},
		// strings
		{"alpha", "abc", true}, {"alpha", "ab1", false},
		{"alphaNum", "abc123", true}, {"alphaNum", "abc_1", false},
		{"alphaDash", "abc_1-2", true}, {"alphaDash", "abc!", false},
		{"chs", "中文", true}, {"chs", "中a", false},
		{"chsAlpha", "中文abc", true}, {"chsAlpha", "中文1", false},
		{"chsAlphaNum", "中文a1", true}, {"chsAlphaNum", "中文!", false},
		{"chsDash", "中文a1_-", true}, {"chsDash", "中文!", false},
		// email / url / ip
		{"email", "a@b.com", true}, {"email", "bad", false}, {"email", "a@localhost", false}, {"email", "a..b@c.com", false},
		{"url", "http://example.com/a?b=1", true}, {"url", "example.com", false}, {"url", "javascript:alert(1)", false},
		{"ip", "127.0.0.1", true}, {"ip", "::1", false},
		{"ip:ipv6", "::1", true}, {"ip:ipv6", "127.0.0.1", false}, {"ip:ipv4", "127.0.0.1", true},
		// China-specific
		{"mobile", "13800138000", true}, {"mobile", "12800138000", false}, {"mobile", "1380013800", false},
		{"idCard", "11010519491231002X", true}, {"idCard", "110105491231002", true}, {"idCard", "12345", false}, {"idCard", "11010519491331002X", false},
		{"zip", "123456", true}, {"zip", "12345", false}, {"zip", "1234567", false},
		{"macAddr", "00:11:22:33:44:55", true}, {"macAddr", "001122334455", false},
		{"activeUrl", "example.com", true}, {"activeUrl", "https://example.com/a", true}, {"activeUrl", "not a domain", false}, {"activeUrl", "localhost", false},
		// in / notIn
		{"in:admin,staff", "admin", true}, {"in:admin,staff", "guest", false},
		{"notIn:admin,staff", "guest", true}, {"notIn:admin,staff", "admin", false},
		// between / notBetween / length / max / min
		{"between:1,10", "5", true}, {"between:1,10", 10, true}, {"between:1,10", "0", false}, {"between:1,10", "11", false},
		{"notBetween:1,10", "0", true}, {"notBetween:1,10", "5", false},
		{"length:2,4", "中文a", true}, {"length:2,4", "中文", true}, {"length:2", "中文", true}, {"length:3", "中文", false},
		{"length:2", []int{1, 2}, true},
		{"max:3", "abc", true}, {"max:2", "abc", false}, {"min:3", "abc", true}, {"min:4", "abc", false},
		// confirm / different / eq / comparisons
		{"confirm", "abc", true}, {"different:other", "abc", true}, {"eq:5", "5", true}, {"eq:5", "6", false},
		{"egt:5", 5, true}, {"egt:5", 4, false}, {"gt:5", 6, true}, {"gt:5", 5, false},
		{"elt:5", 5, true}, {"elt:5", 6, false}, {"lt:5", 4, true}, {"lt:5", 5, false},
		// date / dateFormat / regex
		{"date", "2024-02-29", true}, {"date", "2024-13-01", false}, {"date", "not-date", false},
		{"dateFormat:Y-m-d", "2024-02-29", true}, {"dateFormat:Y-m-d", "2024/02/29", false}, {"dateFormat:Y-m-d", "2024-02-30", false},
		{"regex:^user_[0-9]+$", "user_123", true}, {"regex:^user_[0-9]+$", "abc", false},
		{"regex:/foo/", "xfooy", true}, {"regex:/foo/", "bar", false},
		// after / before
		{"after:2024-02-01", "2024-02-02", true}, {"after:2024-02-01", "2024-02-01", true}, {"after:2024-02-01", "2024-01-31", false},
		{"before:2024-02-01", "2024-01-31", true}, {"before:2024-02-01", "2024-02-01", true}, {"before:2024-02-01", "2024-02-02", false},
		// 空值跳过普通规则
		{"min:3", "", true}, {"email", "", true}, {"length:3", "", true},
	}
	for _, tc := range cases {
		data := map[string]any{}
		if tc.rule == "confirm" {
			data["v_confirm"] = "abc"
		}
		if strings.HasPrefix(tc.rule, "different:") {
			data["other"] = "xyz"
		}
		_ = validateTP(t, tc.rule, tc.val, data, !tc.pass)
	}
}

func TestTPCrossFieldRules(t *testing.T) {
	// confirm 默认推导/显式指定与严格比较
	_ = validateTP(t, "confirm", "abc", map[string]any{"v_confirm": "abc"}, false)
	_ = validateTP(t, "confirm", "abc", map[string]any{"v_confirm": "abcd"}, true)
	_ = validateTP(t, "confirm:password", "abc", map[string]any{"password": "abc"}, false)
	_ = validateTP(t, "confirm:password", 1, map[string]any{"password": "1"}, true)
	// different
	_ = validateTP(t, "different:password", "abc", map[string]any{"password": "xyz"}, false)
	_ = validateTP(t, "different:password", "abc", map[string]any{"password": "abc"}, true)
	_ = validateTP(t, "different:password", "abc", map[string]any{}, true)
	// 比较字段参数 vs 字面量参数
	_ = validateTP(t, "gt:limit", 6, map[string]any{"limit": 5}, false)
	_ = validateTP(t, "gt:limit", 5, map[string]any{"limit": 5}, true)
	_ = validateTP(t, "gt:5", 6, map[string]any{}, false)
	_ = validateTP(t, "gt:5", 4, map[string]any{}, true)
	_ = validateTP(t, "gt:limit", 6, map[string]any{}, true)
	// afterWith / beforeWith
	_ = validateTP(t, "afterWith:start", "2024-01-02", map[string]any{"start": "2024-01-01"}, false)
	_ = validateTP(t, "afterWith:start", "2024-01-01", map[string]any{"start": "2024-01-02"}, true)
	_ = validateTP(t, "beforeWith:start", "2024-01-01", map[string]any{"start": "2024-01-02"}, false)
	_ = validateTP(t, "beforeWith:start", "2024-01-02", map[string]any{"start": "2024-01-01"}, true)
	// requireIf / requireWith
	_ = validateTP(t, "requireIf:type,1", "", map[string]any{"type": 1}, true)
	_ = validateTP(t, "requireIf:type,1", "", map[string]any{"type": 2}, false)
	_ = validateTP(t, "requireIf:type,1", "ok", map[string]any{"type": 1}, false)
	_ = validateTP(t, "requireWith:flag", "", map[string]any{"flag": "yes"}, true)
	_ = validateTP(t, "requireWith:flag", "", map[string]any{"flag": ""}, false)
	_ = validateTP(t, "requireWith:flag", "ok", map[string]any{"flag": "yes"}, false)
}

func TestFromRulesEErrorsAndFromRulesCompat(t *testing.T) {
	for _, rules := range []map[string]string{
		{"x": "token"},
		{"x": "unique:user,email"},
		{"x": "requireCallback:check"},
		{"x": "min:abc"},
		{"x": "between:1"},
		{"x": "regex:["},
		{"x": "dateFormat:Q"},
		{"x": "ip:bad"},
	} {
		if _, err := validate.FromRulesE(rules); err == nil {
			t.Fatalf("FromRulesE(%v) 应返回错误", rules)
		} else if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("FromRulesE 错误应为 invalid_argument: %T %v", err, err)
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("FromRules 未知规则应 panic")
			}
		}()
		validate.FromRules(map[string]string{"x": "token"})
	}()
	// FromRules 对已知规则的旧精确消息/字段名/Rule 名保持。
	rs := validate.FromRules(map[string]string{"name": "require|min:3", "role": "in:admin,staff"})
	ve := asVErr(t, rs.ValidateMap(map[string]any{"name": "a", "role": "guest"}))
	rules := map[string]string{}
	for _, f := range ve.Fields {
		rules[f.Rule] = f.Message
	}
	if rules["min"] != "name 长度不能小于 3" {
		t.Fatalf("min 旧消息不兼容: %+v", ve.Fields)
	}
	if rules["oneof"] != "role 取值必须为 [admin, staff] 之一" {
		t.Fatalf("oneof 旧消息不兼容: %+v", ve.Fields)
	}
}

func TestRuleSetImmutableScenesAndMessages(t *testing.T) {
	base := mustRules(t, map[string]string{
		"username": "require|min:3|max:30",
		"email":    "require|email",
		"age":      "requireIf:role,admin|between:1,120",
	})
	messages := map[string]string{
		"username.require": "用户名必填",
		"username.min":     "用户名至少 :1 个字符",
		"username.max":     "用户名最多 :1 个字符",
		"between":          ":attribute 必须在 :1-:2 之间（:rule）",
	}
	scene := base.Scene("edit").
		Only("username", "email").
		Append("username", "max:10").
		Remove("email").
		Messages(messages)
	// 原 RuleSet 未被修改：仍校验 email 与 age。
	ve := asVErr(t, base.ValidateMap(map[string]any{"username": "a", "email": "bad", "age": 200, "role": "admin"}))
	if ve.Len() != 3 {
		t.Fatalf("原 RuleSet 不应被场景链修改，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	// 场景只校验 username/email 且 email 被移除。
	if err := scene.ValidateMap(map[string]any{"username": "alice", "email": "bad"}); err != nil {
		t.Fatalf("scene 移除 email 后应通过: %v", err)
	}
	ve = asVErr(t, scene.ValidateMap(map[string]any{"username": "a", "email": "bad"}))
	if ve.Len() != 1 || ve.Fields[0].Field != "username" || ve.Fields[0].Message != "用户名至少 3 个字符" {
		t.Fatalf("场景/消息不符: %+v", ve.Fields)
	}
	ve = asVErr(t, scene.ValidateMap(map[string]any{"username": "12345678901", "email": "bad"}))
	if ve.Len() != 1 || ve.Fields[0].Message != "用户名最多 10 个字符" {
		t.Fatalf("Append max 消息不符: %+v", ve.Fields)
	}
	ve = asVErr(t, scene.ValidateMap(map[string]any{"username": "", "email": "bad"}))
	if ve.Len() != 1 || ve.Fields[0].Message != "用户名必填" {
		t.Fatalf("field.rule 自定义消息未生效: %+v", ve.Fields)
	}
	// 通用 rule 消息 + :1/:2/:rule 占位符
	messaged := base.Messages(messages)
	ve = asVErr(t, messaged.ValidateMap(map[string]any{"username": "alice", "email": "bad", "age": 200, "role": "admin"}))
	var ageMsg string
	for _, f := range ve.Fields {
		if f.Field == "age" {
			ageMsg = f.Message
		}
	}
	if ageMsg != "age 必须在 1-120 之间（1,120）" {
		t.Fatalf("占位符消息不符: %q (all=%+v)", ageMsg, ve.Fields)
	}
	// 字段级优先于规则级；别名键兼容。
	custom := mustRules(t, map[string]string{"username": "require"}).
		Messages(map[string]string{"require": "通用必填", "username.require": "字段必填"})
	ve = asVErr(t, custom.ValidateMap(map[string]any{"username": ""}))
	if ve.Fields[0].Message != "字段必填" {
		t.Fatalf("消息优先级不符: %+v", ve.Fields)
	}
	custom2 := mustRules(t, map[string]string{"username": "require"}).
		Messages(map[string]string{"username.required": "别名键必填"})
	ve = asVErr(t, custom2.ValidateMap(map[string]any{"username": ""}))
	if ve.Fields[0].Message != "别名键必填" {
		t.Fatalf("规则别名消息键不符: %+v", ve.Fields)
	}
	// Remove 别名与整字段移除
	removed := mustRules(t, map[string]string{"u": "require|min:3"}).Remove("u", "required", "min")
	if err := removed.ValidateMap(map[string]any{"u": ""}); err != nil {
		t.Fatalf("Remove 指定规则后不应再报错: %v", err)
	}
	removedAll := mustRules(t, map[string]string{"u": "require"}).Remove("u")
	if err := removedAll.ValidateMap(map[string]any{"u": ""}); err != nil {
		t.Fatalf("Remove 整字段后不应再报错: %v", err)
	}
}

func TestRuleSetConcurrentReuse(t *testing.T) {
	base := mustRules(t, map[string]string{"username": "require|min:3", "email": "email"})
	scene := base.Scene("edit").Only("username").Messages(map[string]string{"username.min": "太短 :1"})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := base.ValidateMap(map[string]any{"username": "alice", "email": "a@b.com"}); err != nil {
					t.Errorf("base 合法输入失败: %v", err)
					return
				}
				if err := scene.ValidateMap(map[string]any{"username": "a"}); err == nil {
					t.Error("scene 非法输入应失败")
					return
				} else if !strings.Contains(err.Error(), "太短 3") {
					t.Errorf("scene 消息不符: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestTPStructTagsAndPriority(t *testing.T) {
	type tpReq struct {
		Username string `json:"username" tp:"require|alphaDash|length:4,25"`
		Email    string `json:"email" tp:"require|email"`
		Age      int    `json:"age" tp:"integer|between:1,120"`
		Confirm  string `json:"confirm" tp:"confirm:email"`
	}
	if err := validate.Struct(tpReq{Username: "tom_1", Email: "a@b.com", Age: 20, Confirm: "a@b.com"}); err != nil {
		t.Fatalf("合法 tp 结构体不应失败: %v", err)
	}
	ve := asVErr(t, validate.Struct(tpReq{Username: "a", Email: "bad", Age: 0, Confirm: "x"}))
	if ve.Len() != 4 {
		t.Fatalf("应返回 4 个字段错误，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	got := map[string]string{}
	for _, f := range ve.Fields {
		got[f.Field] = f.Rule
	}
	if got["username"] != "length" || got["email"] != "email" || got["age"] != "between" || got["confirm"] != "confirm" {
		t.Fatalf("tp 结构体错误字段/规则不符: %+v", ve.Fields)
	}

	type mixedReq struct {
		Username string `json:"username" validate:"required,min=4" tp:"require|min:1"`
		Nick     string `json:"nick" tp:"require|min:3"`
		Skipped  string `json:"skipped" validate:"-" tp:"require"`
	}
	// validate 优先：tp min:1 不执行，只报 validate min=4，且不重复。
	ve = asVErr(t, validate.Struct(mixedReq{Username: "abc", Nick: "nick", Skipped: ""}))
	if ve.Len() != 1 || ve.Fields[0].Field != "username" || !strings.Contains(ve.Fields[0].Message, "4") {
		t.Fatalf("validate 优先级应阻止 tp 规则: %+v", ve.Fields)
	}
	for _, f := range ve.Fields {
		if strings.Contains(f.Message, "小于 1") {
			t.Fatalf("不应执行 tp min:1: %+v", f)
		}
	}
	// validate 通过时 tp 字段仍然执行；validate:"-" 字段跳过 tp。
	ve = asVErr(t, validate.Struct(mixedReq{Username: "abcd", Nick: "", Skipped: ""}))
	if ve.Len() != 1 || ve.Fields[0].Field != "nick" || ve.Fields[0].Rule != "required" {
		t.Fatalf("tp 回退字段校验不符: %+v", ve.Fields)
	}
	// 同时失败时合并错误且不重复 username。
	ve = asVErr(t, validate.Struct(mixedReq{Username: "a", Nick: "", Skipped: ""}))
	if ve.Len() != 2 {
		t.Fatalf("应合并 validate+tp 两条错误，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	seen := map[string]int{}
	for _, f := range ve.Fields {
		seen[f.Field]++
	}
	if seen["username"] != 1 || seen["nick"] != 1 {
		t.Fatalf("字段错误应各一条: %+v", ve.Fields)
	}

	// 字段名解析 json → form → Go；tp 字段错误名称对齐。
	type namesReq struct {
		J string `json:"json_name,omitempty" tp:"require"`
		F string `form:"form_name" tp:"require"`
		G string `tp:"require"`
	}
	namesVe := asVErr(t, validate.Struct(namesReq{}))
	nameSet := map[string]bool{}
	for _, f := range namesVe.Fields {
		nameSet[f.Field] = true
	}
	for _, want := range []string{"json_name", "form_name", "G"} {
		if !nameSet[want] {
			t.Fatalf("tp 字段名缺少 %q: %+v", want, namesVe.Fields)
		}
	}

	// 空指针/非结构体安全。
	var nilTyped *tpReq
	if err := validate.Struct(nilTyped); err == nil {
		t.Fatal("nil 指针结构体应失败（沿用 validator 行为）")
	}
}

func TestValidationDocsRuleTable(t *testing.T) {
	raw, err := os.ReadFile("../docs/03-API设计规范.md")
	if err != nil {
		t.Fatalf("读取 docs/03 失败: %v", err)
	}
	doc := string(raw)
	for _, want := range []string{
		"FromRulesE", "tp:", "data.fields",
		"require", "number", "integer", "float", "boolean", "accepted",
		"alpha", "alphaNum", "alphaDash", "chs", "chsAlpha", "chsAlphaNum", "chsDash",
		"email", "url", "ip", "mobile", "idCard", "zip", "macAddr", "activeUrl",
		"in", "notIn", "between", "notBetween", "length", "max", "min",
		"confirm", "different", "eq", "egt", "gt", "elt", "lt",
		"date", "dateFormat", "regex", "after", "before", "afterWith", "beforeWith",
		"requireIf", "requireWith", "requireCallback", "unique",
		"Validator", "WithRule", "WithMessages", "RuleFunc", "WithValidator",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("docs/03 §9 规则表缺少已实现规则/契约 %q", want)
		}
	}
}
