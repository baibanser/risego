// Package routes 路由注册（bootstrap 调用；controller 依赖经参数注入）。
// RBAC 权限逐路由声明：post.create / post.update（种子见 bootstrap）。
package routes

import (
	"github.com/baibanser/risego"
	"github.com/baibanser/risego/examples/blog-api/app/api/controller"
	"github.com/baibanser/risego/middleware"
)

func Register(r *risego.Router, users *controller.UserController, posts *controller.PostController) {
	r.Group("/api/v1", func(g *risego.Group) {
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
