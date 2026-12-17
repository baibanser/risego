// Package routes 路由注册（bootstrap 调用；controller 依赖经参数注入）。
// /api/v1 分组整体挂 RBAC 认证中间件；RBAC 权限逐路由声明：
// post.create / post.update（种子见 bootstrap）。
package routes

import (
	"github.com/baibanser/risego"
	"github.com/baibanser/risego/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/middleware"
)

func Register(r *risego.Router, authMW risego.Middleware, users *controller.UserController, posts *controller.PostController) {
	// OpenAPI 文档：显式登记 operation 后经 Handler 提供 /openapi.json（示例接入）。
	spec := OpenAPI()
	r.Get("/openapi.json", func(c *risego.Context) error {
		c.ServeHTTP(spec.Handler())
		return nil
	})
	r.Group("/api/v1", func(g *risego.Group) {
		// rbac.Middleware 替代 TokenAuth：Token → 自动查表装配 Permissions（ADR-013）。
		// 仅作用于 API 分组，Web 页面无需 Bearer Token。
		g.Use(authMW)

		g.Get("/users", users.Index)
		g.Get("/users/{id}", users.Show)
		g.Post("/users", users.Create)

		g.Get("/posts", posts.Index)
		g.Get("/posts/{id}", posts.Show)
		g.Post("/posts", middleware.RequirePermission("post.create")(posts.Create))
		g.Put("/posts/{id}", middleware.RequirePermission("post.update")(posts.Update))
		g.Delete("/posts/{id}", posts.Destroy)
	})
}
