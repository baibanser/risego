// Package validate 是 RiseGo 的验证实现（D08）：
// go-playground/validator 为权威实现；ThinkPHP 字符串规则经 FromRules
// 翻译为同一套校验，两者共用 *validate.Errors 与 i18n 机制。
package validate

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/baibanser/risego/errs"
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
	// validator 实例自身并发安全（go-playground/validator）；无全局自定义注册，
	// v1.7.4 P-01 移除包级互斥锁，避免所有请求校验被串行化。
	v = newValidator()
	// TP 规则 → 消息生成（避免不同规则占位符数量不一致导致 fmt 产生 %!(EXTRA ...)）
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
	// TP 规则名 → validator 标签名（D08 映射表，M1 冻结子集）
	tpMap = map[string]func(arg string) string{
		"require":  func(string) string { return "required" },
		"required": func(string) string { return "required" },
		"min":      func(a string) string { return "min=" + a },
		"max":      func(a string) string { return "max=" + a },
		"email":    func(string) string { return "email" },
		"url":      func(string) string { return "url" },
		"in":       func(a string) string { return "oneof=" + strings.ReplaceAll(a, ",", " ") },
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

func toFieldError(field string, ve validator.FieldError) FieldError {
	rule := ve.Tag()
	param := ve.Param()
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

// Struct 校验结构体（权威路径，读取 validate:"..." 标签）。
// 未命中返回 nil；命中返回 *Errors（可 errors.As 判定）。
func Struct(dst any) error {
	err := v.Struct(dst)
	if err == nil {
		return nil
	}
	var ves validator.ValidationErrors
	if errors.As(err, &ves) {
		out := &Errors{}
		for _, fe := range ves {
			out.Fields = append(out.Fields, toFieldError(fe.Field(), fe))
		}
		return out
	}
	return errs.Wrap(err, "internal_error", "校验器内部错误")
}

// RuleSet 是 FromRules 的产物，绑定一组 TP 字符串规则。
type RuleSet struct {
	fields []ruleField
}

type ruleField struct {
	name string
	tag  string
}

// FromRules 把 TP 字符串规则翻译为 validator 标签（兼容层，P1）。
// 语法：{"username": "require|min:3|max:30"}。
func FromRules(rules map[string]string) *RuleSet {
	rs := &RuleSet{}
	for name, spec := range rules {
		rs.fields = append(rs.fields, ruleField{name: name, tag: translate(spec)})
	}
	return rs
}

func translate(spec string) string {
	parts := strings.Split(spec, "|") // TP 竖线分隔（Validate.php:516 语义）
	tags := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		name, arg, _ := strings.Cut(p, ":")
		fn, ok := tpMap[name]
		if !ok {
			// 未映射规则在启动期显式失败，禁止静默跳过
			panic(fmt.Sprintf("validate: 未支持的 TP 规则 %q（规则集 %q）", name, spec))
		}
		tags = append(tags, fn(arg))
	}
	return strings.Join(tags, ",")
}

// ValidateMap 对 map 数据执行规则校验（TP 兼容路径）。
func (rs *RuleSet) ValidateMap(data map[string]any) error {
	out := &Errors{}
	for _, f := range rs.fields {
		val, ok := data[f.name]
		if !ok {
			val = nil
		}
		err := v.Var(val, f.tag)
		if err == nil {
			continue
		}
		var ves validator.ValidationErrors
		if errors.As(err, &ves) {
			for _, fe := range ves {
				out.Fields = append(out.Fields, toFieldError(f.name, fe))
			}
		} else {
			out.Fields = append(out.Fields, FieldError{Field: f.name, Rule: f.tag, Message: err.Error()})
		}
	}
	if len(out.Fields) == 0 {
		return nil
	}
	return out
}
