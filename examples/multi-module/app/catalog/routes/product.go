// Package routes 注册 catalog 模块资源路由（显式认证包装注入）。
package routes

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/examples/multi-module/app/catalog/controller"
)

// RegisterProductRoutes 注册商品路由；auth 由应用装配层显式传入（如 routes.RequireAuth）。
func RegisterProductRoutes(g *risego.Group, ctrl *controller.ProductController, auth func(risego.Handler) risego.Handler) {
	if auth == nil {
		panic("catalog/routes.RegisterProductRoutes: auth 不能为空")
	}
	g.Get("/products", auth(ctrl.Index))
	g.Get("/products/{id}", auth(ctrl.Show))
	g.Post("/products", auth(ctrl.Create))
}
