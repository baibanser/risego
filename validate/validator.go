package validate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/baibanser/risego/v2/errs"
	"github.com/go-playground/validator/v10"
)

// RuleFunc 是实例级 TP 兼容规则回调（RG20-028）：
// 返回 nil 表示通过；返回普通 error 表示字段校验失败（错误文本作为默认消息）；
// 返回 *errs.Error 或 context.Canceled/context.DeadlineExceeded 视为系统错误向上传播。
// data 为本次校验数据的浅拷贝（只读约定），param 为规则冒号后的原始参数。
type RuleFunc func(ctx context.Context, value any, param string, data map[string]any) error

// injectedRule 是实例注册的自定义规则（不可变，New 后不修改）。
type injectedRule struct {
	name string // 规范展示名（FieldError.Rule）
	fn   RuleFunc
}

type validatorConfig struct {
	rules    map[string]injectedRule
	messages map[string]string
}

// Option 配置 Validator 构造（仅作用于 New，不提供全局可变注册表）。
type Option func(*validatorConfig)

// WithRule 在实例级注册自定义 TP 规则（含可注入的 unique/requireCallback），
// 规则名大小写不敏感；空名、含 |/: 或空白、与内置规则/别名冲突、nil 回调、
// 重复注册均在 New 构造期 panic（显式配置错误，不静默覆盖）。
func WithRule(name string, fn RuleFunc) Option {
	return func(cfg *validatorConfig) {
		raw := strings.TrimSpace(name)
		canonical := strings.ToLower(raw)
		if canonical == "" {
			panic("validate: WithRule 规则名不能为空")
		}
		if strings.ContainsAny(canonical, "|: \t\r\n") {
			panic(fmt.Sprintf("validate: WithRule 规则名 %q 含非法字符", name))
		}
		if _, builtin := tpRuleAliases[canonical]; builtin {
			panic(fmt.Sprintf("validate: WithRule 不能覆盖内置规则 %q", name))
		}
		if _, dup := cfg.rules[canonical]; dup {
			panic(fmt.Sprintf("validate: WithRule 规则 %q 重复注册", name))
		}
		if fn == nil {
			panic(fmt.Sprintf("validate: WithRule 规则 %q 回调不能为空", name))
		}
		display := raw
		if canonicalName, ok := tpInjectableRules[canonical]; ok {
			display = canonicalName
		}
		cfg.rules[canonical] = injectedRule{name: display, fn: fn}
	}
}

// WithMessages 在实例级配置消息（支持 "field.rule"/"rule" 两级键与
// ":attribute/:rule/:1/:2" 占位符）；多次调用按顺序合并，后配置覆盖先配置。
func WithMessages(messages map[string]string) Option {
	return func(cfg *validatorConfig) {
		for k, msg := range messages {
			cfg.messages[k] = msg
		}
	}
}

// Validator 是实例级验证器：持有实例私有的验证配置（规则/消息），
// New 构造完成后不可变，可并发复用；不读写任何包级可变注册表。
type Validator struct {
	gp       *validator.Validate
	rules    map[string]injectedRule
	messages map[string]string
}

// New 构造实例级验证器；未配置的规则/消息使用内置默认行为。
func New(opts ...Option) *Validator {
	cfg := &validatorConfig{
		rules:    make(map[string]injectedRule),
		messages: make(map[string]string),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	return &Validator{
		gp:       newValidator(),
		rules:    cfg.rules,
		messages: cfg.messages,
	}
}

var defaultValidator = New()

// Struct 使用包级默认实例校验结构体（见 Validator.Struct）。
func Struct(dst any) error { return defaultValidator.Struct(dst) }

// Struct 用实例配置校验结构体：validate 标签走 go-playground，无 validate 标签的
// 顶层导出字段按 tp 标签执行兼容规则；实例消息覆盖两套路径的默认消息，实例规则
// 可被 tp 标签引用。RuleFunc 经 Struct 调用时 ctx 为 context.Background()；
// 返回 *Errors 表示校验失败，自定义规则返回系统错误时原样返回。
func (v *Validator) Struct(dst any) error {
	if v == nil {
		panic("validate: nil Validator")
	}
	var out *Errors
	if err := v.gp.Struct(dst); err != nil {
		var ves validator.ValidationErrors
		if !errors.As(err, &ves) {
			return errs.Wrap(err, "internal_error", "校验器内部错误")
		}
		out = &Errors{}
		for _, fe := range ves {
			out.Fields = append(out.Fields, toFieldError(fe.Field(), fe, v.messages))
		}
	}
	tpes, sysErr := collectTPStructErrors(dst, v.rules, v.messages, context.Background())
	if sysErr != nil {
		return sysErr
	}
	if len(tpes) > 0 {
		if out == nil {
			out = &Errors{}
		}
		out.Fields = append(out.Fields, tpes...)
	}
	if out == nil {
		return nil
	}
	return out
}

// ValidateMap 用实例配置校验规则 map（TP 兼容路径）：实例注册的自定义规则可在
// 规则串中按名引用；ctx 透传给 RuleFunc；返回 *Errors 表示字段校验失败。
func (v *Validator) ValidateMap(ctx context.Context, rules map[string]string, data map[string]any) error {
	if v == nil {
		panic("validate: nil Validator")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rs, err := fromRules(rules, v.rules)
	if err != nil {
		return err
	}
	return validateRuleSet(rs, ctx, data, v.rules, v.messages)
}

func fromRules(rules map[string]string, custom map[string]injectedRule) (*RuleSet, error) {
	rs := &RuleSet{}
	names := make([]string, 0, len(rules))
	for name := range rules {
		names = append(names, name)
	}
	sortStrings(names)
	for _, name := range names {
		parsed, err := parseRuleSpec(rules[name], custom)
		if err != nil {
			return nil, err
		}
		rs.fields = append(rs.fields, ruleField{name: name, rules: parsed})
	}
	return rs, nil
}

// validateRuleSet 执行不可变 RuleSet；custom/messages 来自实例或 RuleSet，本次调用内只读。
func validateRuleSet(rs *RuleSet, ctx context.Context, data map[string]any, custom map[string]injectedRule, messages map[string]string) error {
	callData := data
	if len(custom) > 0 {
		callData = make(map[string]any, len(data))
		for k, val := range data {
			callData[k] = val
		}
	}
	env := &evalEnv{
		ctx:      ctx,
		rules:    custom,
		data:     callData,
		lookup:   func(key string) (any, bool) { return lookupTPData(data, key) },
		messages: messages,
	}
	out := &Errors{}
	for _, f := range rs.fields {
		val, ok := data[f.name]
		if !ok {
			val = nil
		}
		fe, sysErr := evalTPField(f.name, f.rules, val, env)
		if sysErr != nil {
			return sysErr
		}
		if fe != nil {
			out.Fields = append(out.Fields, *fe)
		}
	}
	if len(out.Fields) == 0 {
		return nil
	}
	return out
}

// isRuleSystemError 判定自定义规则返回的错误是否应中止校验并向上传播。
func isRuleSystemError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ee *errs.Error
	return errors.As(err, &ee)
}

// customValidatorMessage 为 go-playground 标签错误查找实例级消息。
func customValidatorMessage(field, rule, param string, messages map[string]string) (string, bool) {
	if len(messages) == 0 {
		return "", false
	}
	for _, key := range []string{field + "." + rule, rule} {
		if tmpl, ok := messages[key]; ok {
			r := tpRule{name: rule, display: rule, arg: param, hasArg: param != ""}
			return applyTPPlaceholders(tmpl, field, r), true
		}
	}
	return "", false
}
