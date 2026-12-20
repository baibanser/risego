// Package routes 导出示例应用共享认证包装与路由接线辅助。
package routes

import "github.com/baibanser/risego/v2"

// RequireAuth 要求 c.User() 非空；与 starter 生成的 routes/auth.go 契约一致，
// 由 bootstrap 在注册模块路由时显式传入。
func RequireAuth(next risego.Handler) risego.Handler {
	return func(c *risego.Context) error {
		if c.User() == nil {
			return risego.ErrUnauthorized
		}
		return next(c)
	}
}
