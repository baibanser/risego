// Package i18n 提供 view 模板的最小 i18n 函数适配（ADR-052）。
//
// 不修改 view.Config 布局、不引入全局 locale：业务在启动期把 Funcs 返回的
// template.FuncMap 合并到 view.Config.Funcs，并在渲染 data 中传入 locale
// （通常由控制器按 lang.ParseAcceptLanguage/Accept-Language 解析）。
// 模板中的 t 返回普通 string，继续遵守 view 的 html/template 自动转义边界（S02）。
package i18n

import (
	"context"
	"html/template"
	"strings"

	"github.com/baibanser/risego/v2/lang"
)

// Funcs 返回可注册到 view.Config.Funcs 的模板函数映射。
// 默认 locale 可省略（默认 zh-CN）；translator 为 nil 时始终返回 fallback。
//
// 注册函数：
//
//	t(locale any, code, fallback string) string
//
// locale 为空/仅空白时使用 defaultLocale；locale 中的 "-" 归一为 "_" 以兼容
// lang.MapTranslator 的 locale key 约定。
func Funcs(tr lang.Translator, defaultLocale ...string) template.FuncMap {
	def := "zh-CN"
	if len(defaultLocale) > 0 && strings.TrimSpace(defaultLocale[0]) != "" {
		def = strings.TrimSpace(defaultLocale[0])
	}
	return template.FuncMap{
		"t": func(locale any, code, fallback string) string {
			loc := localeString(locale)
			if loc == "" {
				loc = normalizeLocale(def)
			}
			if tr == nil {
				return fallback
			}
			ctx := lang.WithLocale(context.Background(), loc)
			return tr.T(ctx, code, fallback)
		},
	}
}

func localeString(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return normalizeLocale(s)
}

func normalizeLocale(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.Replace(s, "-", "_", 1)
}
