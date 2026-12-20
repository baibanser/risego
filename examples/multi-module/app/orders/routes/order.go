// Package routes 注册 orders 模块资源路由（显式认证包装注入）。
package routes

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/examples/multi-module/app/orders/controller"
)

// RegisterOrderRoutes 注册订单路由；auth 由应用装配层显式传入（如 routes.RequireAuth）。
func RegisterOrderRoutes(g *risego.Group, ctrl *controller.OrderController, auth func(risego.Handler) risego.Handler) {
	if auth == nil {
		panic("orders/routes.RegisterOrderRoutes: auth 不能为空")
	}
	g.Get("/orders", auth(ctrl.Index))
	g.Get("/orders/{id}", auth(ctrl.Show))
	g.Post("/orders", auth(ctrl.Create))
}
