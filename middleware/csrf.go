package middleware

import (
	"net/http"
	"strings"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// CSRF CSRF 中间件（S03，总纲 §6.4 的关键规则）：
// 仅作用于「Cookie 认证的写请求」；Bearer Token 请求跳过（不可被第三方页面自动携带）。
// 双提交模式：会话中存储令牌，写请求须在 X-Csrf-Token 头或 _csrf 表单字段回传一致值。
// 该规则必须写入使用文档，否则前后端会互相踩。
func CSRF() risego.Middleware {
	return func(next risego.Handler) risego.Handler {
		return func(c *risego.Context) error {
			// Bearer Token 跳过（文档约定）
			if strings.HasPrefix(strings.ToLower(c.Header("Authorization")), "bearer ") {
				return next(c)
			}
			// 安全方法跳过
			switch c.Request().Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
				return next(c)
			}
			s := c.Session()
			if s == nil {
				return errs.NewError("internal_error", "CSRF 需要先启用 middleware.Session")
			}
			// 无 Cookie 会话的写请求：视为跨站（无会话即无合法来源）
			// ——仍要求令牌：新会话令牌与请求携带必不一致
			expected := s.CSRFToken()
			got := c.Header("X-Csrf-Token")
			if got == "" {
				got = c.Post("_csrf")
				if got == "" && !isJSONContentType(c) {
					got = c.Request().PostFormValue("_csrf")
				}
			}
			if got == "" || !constantTimeEqual(got, expected) {
				return errs.ErrForbidden // 403（S03）
			}
			return next(c)
		}
	}
}

func isJSONContentType(c *risego.Context) bool {
	return strings.HasPrefix(strings.ToLower(c.Request().Header.Get("Content-Type")), "application/json")
}

// constantTimeEqual 恒定时间比较（S08 同款纪律，避免令牌逐字节泄露）。
func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
