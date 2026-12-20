package routes

import (
	"github.com/baibanser/risego/v2"

	"example.com/risego-ai-t01/controller"
	"example.com/risego-ai-t01/service"
)

// Register 注册 /api/v1/users 路由；全部端点必须经过认证包装 auth。
func Register(r *risego.Router, svc *service.Service, auth risego.Middleware) {
	if auth == nil {
		panic("routes.Register: auth 不能为空")
	}
	ctrl := controller.New(svc)
	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(auth)
		g.Get("/users", ctrl.Index)
		g.Get("/users/{id}", ctrl.Show)
		g.Post("/users", ctrl.Create)
	})
}
