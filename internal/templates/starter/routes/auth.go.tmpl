// Package routes 共享认证前置检查（所有生成 CRUD 与 /admin 路由复用）。
package routes

import "github.com/baibanser/risego/v2"

// RequireAuth 要求 c.User() 非空；需在 bootstrap 装配 TokenAuth 或 Session+RBAC 等认证中间件。
// 生成的模块 CRUD 路由通过显式参数注入该认证包装（不跨包依赖私有 helper）。
func RequireAuth(next risego.Handler) risego.Handler {
	return func(c *risego.Context) error {
		if c.User() == nil {
			return risego.ErrUnauthorized
		}
		return next(c)
	}
}
