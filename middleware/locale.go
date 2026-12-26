// Package middleware 补充 locale 中间件（总纲 §11.3，v1.1.x P1）：
// 会话优先，Accept-Language 兜底 → ctx.Locale() + lang.WithLocale(ctx)。
package middleware

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/lang"
)

// Locale 解析请求 locale（v1.1.2 深化）：会话优先，Accept-Language 兜底。
// 1. c.Session() 存在且含 "locale" 字符串值（用户改过语言）→ 使用会话值；
// 2. 否则 Accept-Language 解析（lang.ParseAcceptLanguage）。
// 装配 ctx.Locale() 与 ctx.Context lang 标记；须在需要 Locale 的中间件之前运行。
func Locale() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			locale := ""
			if sess := c.Session(); sess != nil {
				if raw, ok := sess.Get("locale"); ok {
					if v, isStr := raw.(string); isStr && v != "" {
						locale = v
					}
				}
			}
			if locale == "" {
				locale = lang.ParseAcceptLanguage(c.Request().Header.Get("Accept-Language"))
			}
			c.SetLocale(locale)
			c.SetContext(lang.WithLocale(c.Context, locale))
			return next(c)
		}
	}
}
