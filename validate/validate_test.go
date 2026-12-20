package validate_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/validate"
)

type createUserReq struct {
	Username string `json:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    validate:"required,email"`
	Password string `json:"password" validate:"required,min=8"`
}

func asVErr(t *testing.T, err error) *validate.Errors {
	t.Helper()
	var ve *validate.Errors
	if !errors.As(err, &ve) {
		t.Fatalf("应返回 *validate.Errors，实际 %T: %v", err, err)
	}
	return ve
}

func TestStructValid(t *testing.T) {
	err := validate.Struct(createUserReq{Username: "tom", Email: "t@x.com", Password: "12345678"})
	if err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
}

func TestStructInvalid(t *testing.T) {
	ve := asVErr(t, validate.Struct(createUserReq{Username: "a", Email: "bad", Password: ""}))
	if ve.Len() != 3 {
		t.Fatalf("应有 3 个字段错误，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	// 首字段摘要可直接当 message
	if ve.Error() == "" {
		t.Fatal("Error() 不得为空")
	}
}

// v1.7.9：字段错误消息必须完整可读，不得出现 fmt 多余参数占位（%!(EXTRA ...)）。
func TestStructMessagesExact(t *testing.T) {
	ve := asVErr(t, validate.Struct(createUserReq{Username: "a", Email: "bad"}))
	got := map[string]string{}
	for _, f := range ve.Fields {
		got[f.Rule] = f.Message
	}
	want := map[string]string{
		"min":      "username 长度不能小于 3",
		"required": "password 不能为空",
		"email":    "email 邮箱格式不正确",
	}
	wantField := map[string]string{
		"min":      "username",
		"required": "password",
		"email":    "email",
	}
	gotField := map[string]string{}
	for _, f := range ve.Fields {
		got[f.Rule] = f.Message
		gotField[f.Rule] = f.Field
	}
	for rule, msg := range want {
		if got[rule] != msg {
			t.Fatalf("%s 消息=%q，期望 %q（全部字段: %+v）", rule, got[rule], msg, ve.Fields)
		}
		if gotField[rule] != wantField[rule] {
			t.Fatalf("%s 字段名=%q，期望 %q（全部字段: %+v）", rule, gotField[rule], wantField[rule], ve.Fields)
		}
	}
	for _, f := range ve.Fields {
		if strings.Contains(f.Message, "%!") || strings.Contains(f.Message, "EXTRA") {
			t.Fatalf("字段消息格式损坏: %+v", f)
		}
	}
}

// R-04：校验错误字段名按 json → form → Go 字段名解析。
func TestStructValidationTagNameResolution(t *testing.T) {
	type req struct {
		JsonOnly string `json:"json_name,omitempty" validate:"required"`
		FormOnly string `form:"form_name" validate:"required"`
		NoTags   string `validate:"required"`
		JsonDash string `json:"-" form:"fallback_name" validate:"required"`
	}
	ve := asVErr(t, validate.Struct(req{}))
	if ve.Len() != 4 {
		t.Fatalf("应有 4 个字段错误，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	want := map[string]string{
		"json_name":     "json_name 不能为空",
		"form_name":     "form_name 不能为空",
		"NoTags":        "NoTags 不能为空",
		"fallback_name": "fallback_name 不能为空",
	}
	got := map[string]string{}
	for _, f := range ve.Fields {
		got[f.Field] = f.Message
	}
	for field, msg := range want {
		if got[field] != msg {
			t.Fatalf("字段 %q 消息=%q，期望 %q（全部字段: %+v）", field, got[field], msg, ve.Fields)
		}
	}
}

// v1.7.9：FromRules 路径的 required/min/max/email/url/oneof 与未知规则消息格式。
func TestRuleMessagesOneofURLMax(t *testing.T) {
	type in struct {
		Role string `validate:"oneof=admin staff"`
		URL  string `validate:"url"`
		Name string `validate:"max=2"`
	}
	ve := asVErr(t, validate.Struct(in{Role: "guest", URL: "not-a-url", Name: "abc"}))
	got := map[string]string{}
	for _, f := range ve.Fields {
		got[f.Rule] = f.Message
	}
	if got["oneof"] != "Role 取值必须为 [admin, staff] 之一" {
		t.Fatalf("oneof 消息不符: %q", got["oneof"])
	}
	if got["url"] != "URL URL 格式不正确" {
		t.Fatalf("url 消息不符: %q", got["url"])
	}
	if got["max"] != "Name 长度不能超过 2" {
		t.Fatalf("max 消息不符: %q", got["max"])
	}

	rs := validate.FromRules(map[string]string{"name": "require"})
	rulesVe := asVErr(t, rs.ValidateMap(map[string]any{}))
	if len(rulesVe.Fields) != 1 || rulesVe.Fields[0].Message != "name 不能为空" {
		t.Fatalf("TP required 消息不符: %+v", rulesVe.Fields)
	}

	// 未映射的 validator 规则走 fallback（仍不得出现 %!）。
	type custom struct {
		Val string `validate:"contains=abc"`
	}
	fb := asVErr(t, validate.Struct(custom{Val: "xyz"}))
	if len(fb.Fields) != 1 || strings.Contains(fb.Fields[0].Message, "%!") {
		t.Fatalf("fallback 消息损坏: %+v", fb.Fields)
	}
}

func TestFromRulesTranslate(t *testing.T) {
	rs := validate.FromRules(map[string]string{
		"username": "require|min:3|max:30",
		"email":    "require|email",
		"role":     "in:admin,staff",
	})
	ve := asVErr(t, rs.ValidateMap(map[string]any{"username": "a", "email": "bad", "role": "guest"}))
	if ve.Len() != 3 {
		t.Fatalf("require/min/in 应各报一条，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	rules := map[string]bool{}
	for _, f := range ve.Fields {
		rules[f.Rule] = true
	}
	// 语义：username="a" 触发 min；email="bad" 触发 email；role="guest" 触发 oneof。
	// 非空值不触发 required（TP require 语义 = validator required）。
	for _, want := range []string{"min", "email", "oneof"} {
		if !rules[want] {
			t.Fatalf("缺少规则 %s: %+v", want, ve.Fields)
		}
	}
}

func TestFromRulesValid(t *testing.T) {
	rs := validate.FromRules(map[string]string{"username": "require|min:3"})
	if err := rs.ValidateMap(map[string]any{"username": "tom"}); err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
}

func TestFromRulesUnknownRulePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("未支持的 TP 规则应 panic（禁止静默跳过）")
		}
	}()
	validate.FromRules(map[string]string{"x": "token"})
}

// v1.7.4 P-01：校验器并发安全（无全局锁），-race 下并发调用无竞态。
func TestStructConcurrentSafe(t *testing.T) {
	type in struct {
		Name  string `validate:"required,min=2"`
		Email string `validate:"email"`
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := validate.Struct(in{Name: "tom", Email: "a@b.com"}); err != nil {
					t.Errorf("合法输入不应失败: %v", err)
					return
				}
				if err := validate.Struct(in{Name: "", Email: "bad"}); err == nil {
					t.Error("非法输入应失败")
					return
				}
			}
		}()
	}
	wg.Wait()
}

// N-08：uuid 规则可读消息与字段名对齐。
func TestStructUUIDRuleMessage(t *testing.T) {
	type in struct {
		RefNo string `json:"ref_no" validate:"required,uuid"`
	}
	if err := validate.Struct(in{RefNo: "550e8400-e29b-41d4-a716-446655440000"}); err != nil {
		t.Fatalf("合法 UUID 不应报错: %v", err)
	}
	ve := asVErr(t, validate.Struct(in{RefNo: "not-a-uuid"}))
	if len(ve.Fields) != 1 || ve.Fields[0].Field != "ref_no" || ve.Fields[0].Rule != "uuid" {
		t.Fatalf("uuid 错误字段/规则不符: %+v", ve.Fields)
	}
	if !strings.Contains(ve.Fields[0].Message, "UUID") {
		t.Fatalf("uuid 错误消息应包含 UUID: %q", ve.Fields[0].Message)
	}
	ve = asVErr(t, validate.Struct(in{}))
	if len(ve.Fields) != 1 || ve.Fields[0].Rule != "required" {
		t.Fatalf("空 UUID 应触发 required: %+v", ve.Fields)
	}
}

// v1.7.5：补齐 Errors/ValidateMap 边界分支覆盖率。
func TestErrorsFormatAndValidateMapBranches(t *testing.T) {
	empty := &validate.Errors{}
	if empty.Error() != "validation failed" || empty.Len() != 0 {
		t.Fatalf("空错误集文案/长度不符: %q %d", empty.Error(), empty.Len())
	}
	one := &validate.Errors{Fields: []validate.FieldError{{Field: "x", Rule: "required", Message: "x 不能为空"}}}
	if one.Error() != "x 不能为空" || one.Len() != 1 {
		t.Fatalf("非空错误集文案不符: %q %d", one.Error(), one.Len())
	}
	rs := validate.FromRules(map[string]string{
		"name":  "require|min:3",
		"email": "email",
	})
	// 缺失字段 + 非法邮箱
	err := rs.ValidateMap(map[string]any{"name": "ab", "email": "bad"})
	if err == nil {
		t.Fatal("非法 map 应返回校验错误")
	}
	var ve *validate.Errors
	if !errors.As(err, &ve) || ve.Len() < 2 {
		t.Fatalf("应包含多条字段错误: %+v", err)
	}
	// 合法 map
	if err := rs.ValidateMap(map[string]any{"name": "alice", "email": "a@b.com"}); err != nil {
		t.Fatalf("合法 map 应通过: %v", err)
	}
}
