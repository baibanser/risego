// Package lang 提供消息翻译接口（文档 06 §8 i18n，v1.1.x P1）：
// Translator 由项目经 App 选项注入；默认 NullTranslator 返回 fallback（行为不变）。
// ctx.Locale() 从请求 Accept-Language 头解析。
package lang

import (
	"context"
	"strings"
)

// Translator 翻译接口：code 为业务码（如 "user.not_found"）或 validate 字段 key，
// fallback 为默认中文文案。返回翻译后的文本。
type Translator interface {
	T(ctx context.Context, code, fallback string) string
}

// NullTranslator 默认实现：始终返回 fallback（零依赖，行为与 v1.0 一致）。
type NullTranslator struct{}

func (NullTranslator) T(_ context.Context, _, fallback string) string { return fallback }

// MapTranslator 基于内嵌 map 的简单翻译器：
// Messages[locale][code] = 翻译文本；Default 为兜底 locale（默认 "zh-CN"）。
type MapTranslator struct {
	Messages map[string]map[string]string
	Default  string
}

func (t MapTranslator) T(ctx context.Context, code, fallback string) string {
	locale := LocaleFromContext(ctx)
	if locale == "" {
		locale = t.Default
	}
	if m, ok := t.Messages[locale]; ok {
		if v, ok := m[code]; ok {
			return v
		}
	}
	// 兜底 locale
	if locale != t.Default {
		if m, ok := t.Messages[t.Default]; ok {
			if v, ok := m[code]; ok {
				return v
			}
		}
	}
	return fallback
}

// localeKey 经 ctx 传递 locale（middleware 设置；与 auth.WithUser 模式一致）。
type localeKey struct{}

// WithLocale 将 locale 写入 ctx（lang.T 查找用）。
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeKey{}, locale)
}

// LocaleFromContext 从 ctx 读取 locale（可能为空）。
func LocaleFromContext(ctx context.Context) string {
	s, _ := ctx.Value(localeKey{}).(string)
	return s
}

// ParseAcceptLanguage 解析 Accept-Language 头，返回最高优先级的 locale 标签。
// 空/无效 → "zh-CN"。
func ParseAcceptLanguage(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return "zh-CN"
	}
	// 取第一个语言标签（简化实现：不做 q 值排序）
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if tag != "" && tag != "*" {
			return strings.Replace(tag, "-", "_", 1)
		}
	}
	return "zh-CN"
}

// wrapErr 供测试或内部使用。
