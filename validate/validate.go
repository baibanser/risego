// Package validate 是 RiseGo 的验证实现（D08）：
// go-playground/validator 为结构体 validate 标签的权威实现；ThinkPHP 风格规则经
// tp 标签或 FromRulesE 适配到同一套 *Errors、字段名与消息机制。
package validate

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
)

// FieldError 单字段错误。
type FieldError struct {
	Field   string
	Rule    string
	Message string
}

// Errors 是字段校验失败的聚合错误，实现 error。
type Errors struct {
	Fields []FieldError
}

func (e *Errors) Error() string {
	if len(e.Fields) == 0 {
		return "validation failed"
	}
	return e.Fields[0].Message
}

func (e *Errors) Len() int { return len(e.Fields) }

var (
	// validator 标签 → 内置中文消息（保持既有精确文案）。
	msgs = map[string]func(field, param string) string{
		"required": func(field, _ string) string { return field + " 不能为空" },
		"min":      func(field, param string) string { return fmt.Sprintf("%s 长度不能小于 %s", field, param) },
		"max":      func(field, param string) string { return fmt.Sprintf("%s 长度不能超过 %s", field, param) },
		"email":    func(field, _ string) string { return field + " 邮箱格式不正确" },
		"uuid":     func(field, _ string) string { return field + " 必须为 UUID 格式" },
		"oneof": func(field, param string) string {
			if param == "" {
				return field + " 取值不在允许范围内"
			}
			return fmt.Sprintf("%s 取值必须为 [%s] 之一", field, strings.ReplaceAll(param, " ", ", "))
		},
		"url": func(field, _ string) string { return field + " URL 格式不正确" },
	}
)

func newValidator() *validator.Validate {
	val := validator.New()
	val.RegisterTagNameFunc(validationTagName)
	return val
}

// validationTagName 校验错误字段名：优先 json → form → Go 字段名（与请求字段对齐）。
func validationTagName(f reflect.StructField) string {
	if name := fieldTagName(f.Tag.Get("json")); name != "" {
		return name
	}
	if name := fieldTagName(f.Tag.Get("form")); name != "" {
		return name
	}
	return f.Name
}

func fieldTagName(tag string) string {
	if i := strings.IndexByte(tag, ','); i >= 0 {
		tag = tag[:i]
	}
	tag = strings.TrimSpace(tag)
	if tag == "" || tag == "-" {
		return ""
	}
	return tag
}

func toFieldError(field string, ve validator.FieldError, messages map[string]string) FieldError {
	rule := ve.Tag()
	param := ve.Param()
	if msg, ok := customValidatorMessage(field, rule, param, messages); ok {
		return FieldError{
			Field:   field,
			Rule:    rule,
			Message: msg,
		}
	}
	format, ok := msgs[rule]
	if !ok {
		return FieldError{
			Field:   field,
			Rule:    rule,
			Message: fmt.Sprintf("%s 校验失败(%s)", field, param),
		}
	}
	return FieldError{
		Field:   field,
		Rule:    rule,
		Message: format(field, param),
	}
}

// RuleSet 是 FromRulesE/FromRules 的产物，绑定一组不可变 TP 字符串规则。
type RuleSet struct {
	fields   []ruleField
	scene    string
	messages map[string]string
}

type ruleField struct {
	name  string
	rules []tpRule
}

func (rs *RuleSet) clone() *RuleSet {
	out := &RuleSet{scene: rs.scene}
	if rs.messages != nil {
		out.messages = make(map[string]string, len(rs.messages))
		for k, val := range rs.messages {
			out.messages[k] = val
		}
	}
	out.fields = make([]ruleField, len(rs.fields))
	for i, f := range rs.fields {
		out.fields[i] = ruleField{name: f.name, rules: append([]tpRule(nil), f.rules...)}
	}
	return out
}

// FromRulesE 解析 TP 字符串规则为不可变 RuleSet（推荐入口）。
// 语法：{"username": "require|min:3|max:30"}；未支持/未知规则返回明确错误，不 panic。
func FromRulesE(rules map[string]string) (*RuleSet, error) {
	return fromRules(rules, nil)
}

// FromRules 解析 TP 字符串规则（历史兼容入口）。
// Deprecated: 新代码请使用 FromRulesE（未知规则返回错误）；本函数保留原签名并在错误时 panic。
func FromRules(rules map[string]string) *RuleSet {
	rs, err := FromRulesE(rules)
	if err != nil {
		panic(err.Error())
	}
	return rs
}

// Scene 返回带场景标签的独立副本；场景规则裁剪通过链式 Only/Append/Remove 显式表达。
func (rs *RuleSet) Scene(name string) *RuleSet {
	out := rs.clone()
	out.scene = name
	return out
}

// Only 返回仅保留指定字段的新 RuleSet（不修改原对象）。
func (rs *RuleSet) Only(fields ...string) *RuleSet {
	keep := make(map[string]bool, len(fields))
	for _, f := range fields {
		keep[f] = true
	}
	out := rs.clone()
	out.fields = out.fields[:0:0]
	for _, f := range rs.fields {
		if keep[f.name] {
			out.fields = append(out.fields, ruleField{name: f.name, rules: append([]tpRule(nil), f.rules...)})
		}
	}
	return out
}

// Append 返回向指定字段追加规则的新 RuleSet（字段不存在则新增；规则非法 fail-fast panic）。
func (rs *RuleSet) Append(field, rule string) *RuleSet {
	parsed, err := parseRuleSpec(rule, nil)
	if err != nil {
		panic(err.Error())
	}
	out := rs.clone()
	for i := range out.fields {
		if out.fields[i].name == field {
			out.fields[i].rules = append(out.fields[i].rules, parsed...)
			return out
		}
	}
	out.fields = append(out.fields, ruleField{name: field, rules: parsed})
	return out
}

// Remove 返回移除规则的新 RuleSet：rules 为空移除整个字段，否则按规范名/别名移除指定规则。
func (rs *RuleSet) Remove(field string, rules ...string) *RuleSet {
	out := rs.clone()
	idx := -1
	for i := range out.fields {
		if out.fields[i].name == field {
			idx = i
			break
		}
	}
	if idx < 0 {
		return out
	}
	if len(rules) == 0 {
		out.fields = append(out.fields[:idx], out.fields[idx+1:]...)
		return out
	}
	rm := make(map[string]string, len(rules))
	for _, spec := range rules {
		name, arg, hasArg := strings.Cut(strings.TrimSpace(spec), ":")
		canon, ok := canonicalRuleName(name)
		if !ok {
			// 未识别规则名按原文匹配（不 panic：Remove 只影响匹配集合）
			rm[strings.ToLower(strings.TrimSpace(name))] = "\x00"
			continue
		}
		if hasArg {
			rm[canon] = arg
		} else {
			rm[canon] = "\x00"
		}
	}
	kept := make([]tpRule, 0, len(out.fields[idx].rules))
	for _, r := range out.fields[idx].rules {
		if arg, ok := rm[r.name]; ok && (arg == "\x00" || arg == r.arg) {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		out.fields = append(out.fields[:idx], out.fields[idx+1:]...)
		return out
	}
	out.fields[idx].rules = kept
	return out
}

// Messages 返回合并自定义消息后的新 RuleSet（不修改原对象）。
// 支持 "field.rule" 与 "rule" 两级键；占位符 :attribute/:rule/:1/:2。
func (rs *RuleSet) Messages(messages map[string]string) *RuleSet {
	out := rs.clone()
	if len(messages) == 0 {
		return out
	}
	if out.messages == nil {
		out.messages = make(map[string]string, len(messages))
	}
	for k, val := range messages {
		out.messages[k] = val
	}
	return out
}

// ValidateMap 对 map 数据执行规则校验（TP 兼容路径）；默认返回全部字段错误
// （每字段首个失败规则），保持既有 ValidateMap 签名与 *Errors 返回类型。
func (rs *RuleSet) ValidateMap(data map[string]any) error {
	return validateRuleSet(rs, context.Background(), data, nil, rs.messages)
}
