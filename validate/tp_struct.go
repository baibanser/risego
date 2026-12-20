package validate

import (
	"context"
	"fmt"
	"reflect"
	"strings"
)

// collectTPStructErrors 校验结构体顶层导出字段中「无 validate 标签、有 tp 标签」的字段
// （validate 优先，含 validate:"-" 与空 validate 标签）；规则错误结构与主路径一致。
// 仅支持顶层导出字段（跨字段规则按同结构体字段的 Go/json/form 名解析）；嵌套 tp 不在此路径范围。
// custom 为实例注入规则；自定义规则返回系统错误时通过 error 返回。
func collectTPStructErrors(dst any, custom map[string]injectedRule, messages map[string]string, ctx context.Context) ([]FieldError, error) {
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() {
		return nil, nil
	}
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, nil
	}
	rt := rv.Type()
	hasTP := false
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if sf.PkgPath != "" {
			continue
		}
		if _, hasValidate := sf.Tag.Lookup("validate"); hasValidate {
			continue
		}
		if spec, ok := sf.Tag.Lookup("tp"); ok && strings.TrimSpace(spec) != "" {
			hasTP = true
			break
		}
	}
	if !hasTP {
		return nil, nil
	}
	data := make(map[string]any, rt.NumField()*3)
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if sf.PkgPath != "" {
			continue
		}
		fv := rv.Field(i)
		if !fv.CanInterface() {
			continue
		}
		val := fv.Interface()
		data[sf.Name] = val
		if name := fieldTagName(sf.Tag.Get("json")); name != "" {
			data[name] = val
		}
		if name := fieldTagName(sf.Tag.Get("form")); name != "" {
			data[name] = val
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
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
		lookup:   func(key string) (any, bool) { v, ok := data[key]; return v, ok },
		messages: messages,
	}
	var out []FieldError
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if sf.PkgPath != "" {
			continue
		}
		if _, hasValidate := sf.Tag.Lookup("validate"); hasValidate {
			continue // validate 优先（包括 validate:"-"、validate:""）
		}
		spec, ok := sf.Tag.Lookup("tp")
		if !ok || strings.TrimSpace(spec) == "" {
			continue
		}
		fv := rv.Field(i)
		if !fv.CanInterface() {
			continue
		}
		rules, err := parseRuleSpec(spec, custom)
		if err != nil {
			// tp 标签属于静态代码配置：与 validator 非法标签一致 fail-fast panic，避免运行期静默跳过。
			panic(fmt.Sprintf("validate: tp 标签字段 %q 解析失败: %v", sf.Name, err))
		}
		fieldName := validationTagName(sf)
		fe, sysErr := evalTPField(fieldName, rules, fv.Interface(), env)
		if sysErr != nil {
			return nil, sysErr
		}
		if fe != nil {
			out = append(out, *fe)
		}
	}
	return out, nil
}
