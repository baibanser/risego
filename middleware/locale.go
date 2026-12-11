// Package middleware 补充 locale 中间件（总纲 §11.3，v1.1.x P1）：
// Accept-Language 解析 → ctx.Locale() + lang.WithLocale(ctx)。
package middleware

import (
	"github.com/baibanser/risego"
	"github.com/baibanser/risego/lang"
)

// Locale 解析请求 Accept-Language → 装配 ctx.Locale() 与 ctx.Context lang 标记。
// 顺序：须在需要 ctx.Locale 的中间件之前。
func Locale() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			locale := lang.ParseAcceptLanguage(c.Request().Header.Get("Accept-Language"))
			c.SetLocale(locale)
			c.Context = lang.WithLocale(c.Context, locale)
			return next(c)
		}
	}
}
