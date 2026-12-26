// Package routes 路由注册（bootstrap 调用；controller 依赖经参数注入）。
// /api/v1 分组整体挂 RBAC 认证中间件（Bearer JWT + 权限注入）。
package routes

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/v2/middleware"
)

// Register 注册 OpenAPI、公开只读接口与需要 JWT/RBAC 的 /api/v1 接口。
// authMW 由 bootstrap 显式传入（rbac.Middleware）；权限逐路由声明：
// post.create / post.update（种子见 bootstrap）。
func Register(r *risego.Router, authMW risego.Middleware, users *controller.UserController, posts *controller.PostController) {
	// OpenAPI 文档：显式登记 operation 后经 Handler 提供 /openapi.json。
	spec := OpenAPI()
	r.Get("/openapi.json", func(c *risego.Context) error {
		c.ServeHTTP(spec.Handler())
		return nil
	})
	// 公开只读：博客文章列表与详情，不校验 Bearer JWT（与 Web 首页/详情页一致）。
	r.Group("/api/v1", func(g *risego.Group) {
		g.Get("/posts", posts.Index)
		g.Get("/posts/{id}", posts.Show)
	})

	// 其余 /api/v1/* 路由：整体 Bearer JWT 认证（rbac.Middleware 自动查表装配 Permissions）。
	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(authMW)

		// API 分组根路径返回接口索引 JSON（未带 Bearer Token 时由 authMW 返回 401 JSON）。
		g.Get("", func(c *risego.Context) error {
			return c.Success("API 索引", map[string]any{
				"name":    "blog-api",
				"version": "v1",
				"base":    "/api/v1",
				"endpoints": []string{
					"GET /api/v1/posts", "GET /api/v1/posts/{id}（公开只读；列表支持 include=author,comments）",
					"GET /api/v1/users", "GET /api/v1/users/{id}", "POST /api/v1/users",
					"PUT /api/v1/users/{id}", "PATCH /api/v1/users/{id}", "DELETE /api/v1/users/{id}",
					"POST /api/v1/posts", "PUT /api/v1/posts/{id}", "DELETE /api/v1/posts/{id}",
				},
			})
		})

		g.Get("/users", users.Index)
		g.Get("/users/{id}", users.Show)
		g.Post("/users", users.Create)
		g.Put("/users/{id}", users.Update)
		g.Patch("/users/{id}", users.Patch)
		g.Delete("/users/{id}", users.Destroy)

		g.Post("/posts", middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), "post.create")(posts.Create))
		g.Put("/posts/{id}", middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), "post.update")(posts.Update))
		g.Delete("/posts/{id}", posts.Destroy)
	})
}
