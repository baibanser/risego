// Package bootstrap 是示例应用的唯一显式装配点：
// 构造各模块 Service/Controller，注册路由并显式传入认证包装。
package bootstrap

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/multi-module/app/catalog/controller"
	catalogroutes "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/routes"
	catalogservice "github.com/baibanser/risego/v2/examples/multi-module/app/catalog/service"
	orderscontroller "github.com/baibanser/risego/v2/examples/multi-module/app/orders/controller"
	ordersroutes "github.com/baibanser/risego/v2/examples/multi-module/app/orders/routes"
	ordersservice "github.com/baibanser/risego/v2/examples/multi-module/app/orders/service"
	"github.com/baibanser/risego/v2/examples/multi-module/routes"
	"github.com/baibanser/risego/v2/middleware"
)

// New 构造示例应用（内存仓储，不依赖数据库配置）。
func New(opts ...risego.Option) *risego.App {
	return buildApp(nil, opts...)
}

// NewWithDB 构造使用 PostgreSQL + ORM 仓储的示例应用；db 生命周期由调用方负责。
func NewWithDB(db *database.DB, opts ...risego.Option) *risego.App {
	return buildAppWithDB(db, nil, opts...)
}

// buildApp 允许 bootstrap 测试注入测试中间件（不对外导出）。
func buildApp(extra []risego.Middleware, opts ...risego.Option) *risego.App {
	return buildAppWithDB(nil, extra, opts...)
}

func buildAppWithDB(db *database.DB, extra []risego.Middleware, opts ...risego.Option) *risego.App {
	app := risego.New(opts...)
	app.Use(middleware.Recover())
	if len(extra) > 0 {
		app.Use(extra...)
	}

	var catalogSvc *catalogservice.ProductService
	var orderSvc *ordersservice.OrderService
	if db != nil {
		catalogSvc = catalogservice.NewProductServiceWithDB(db)
		orderSvc = ordersservice.NewOrderServiceWithDB(db, catalogSvc) // 跨模块协作：接口注入 catalog 实现
	} else {
		catalogSvc = catalogservice.NewProductService()
		orderSvc = ordersservice.NewOrderService(catalogSvc)
	}
	catalogCtrl := controller.NewProductController(catalogSvc)
	orderCtrl := orderscontroller.NewOrderController(orderSvc)

	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(c *risego.Context) error {
			return c.Success("ok", map[string]any{"status": "up"})
		})
		r.Group("/api/v1", func(g *risego.Group) {
			catalogroutes.RegisterProductRoutes(g, catalogCtrl, routes.RequireAuth)
			ordersroutes.RegisterOrderRoutes(g, orderCtrl, routes.RequireAuth)
		})
	})
	return app
}
