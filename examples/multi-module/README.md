# 多模块示例（examples/multi-module）

演示 RiseGo 应用的多模块组织：`catalog` 与 `orders` 两个业务模块彼此不直接 import 对方内部包，
通过消费方接口 + `bootstrap` 显式注入协作；共享目录 `app/common` 只放跨模块公共内容。
示例使用内存仓储实现，不依赖数据库或外部服务，可直接运行与测试。

## 目录结构

~~~text
examples/multi-module/
├── main.go
├── bootstrap/
│   ├── app.go              # 唯一显式装配点：构造 Service/Controller、注册路由、传入 RequireAuth
│   ├── app_test.go         # 未认证 401 / 认证后业务流程 / 校验失败
│   └── module_boundary_test.go # 扫描模块 import，禁止跨模块内部包依赖
├── routes/auth.go          # 共享 RequireAuth 认证包装
└── app/
    ├── common/README.md    # 共享层说明
    ├── catalog/
    │   ├── controller/
    │   ├── model/
    │   ├── service/
    │   ├── validate/
    │   └── routes/product.go
    └── orders/
        ├── controller/
        ├── model/
        ├── service/        # 定义 Catalog 接口，由 bootstrap 注入 catalog 实现
        ├── validate/
        └── routes/order.go
~~~

## 模块边界

- 模块内依赖方向：controller → service / validate / model；service → model；routes → controller。
- 模块之间不直接 import 对方的 controller/service/model/validate；`orders/service` 定义 `Catalog` 接口，
  `bootstrap/app.go` 把 `catalog` 的 `ProductService` 注入给 `orders` 服务。
- `app/common` 只放真正跨模块复用的模型/契约/支持代码，不提供 controller/routes，也不作为 `make:module common` 目标。
- 模块路由显式接收认证包装 `func(risego.Handler) risego.Handler`（本示例为 `routes.RequireAuth`），不依赖根 routes 私有 helper。
- 不同模块资源默认表名与路由路径可能相同，实际项目中同名资源应使用不同表名/路由前缀，避免运行期冲突。

## 生成与接线

`rise make:module <module>` 只创建标准目录/`app/<module>/routes/doc.go`/基础测试与 README，不修改 bootstrap；
资源路由由 `rise make:crud <Name> --dir <module>` 生成到 `app/<module>/routes/<table>.go`。
装配层显式构造并注册（伪代码）：

~~~text
catalogSvc := catalogservice.NewProductService()
orderSvc := ordersservice.NewOrderService(catalogSvc)
app.Routes(func(r *risego.Router) {
    r.Group("/api/v1", func(g *risego.Group) {
        catalogroutes.RegisterProductRoutes(g, catalogcontroller.NewProductController(catalogSvc), routes.RequireAuth)
        ordersroutes.RegisterOrderRoutes(g, orderscontroller.NewOrderController(orderSvc), routes.RequireAuth)
    })
})
~~~

## 运行与测试

~~~bash
cd examples/multi-module
go run .                    # 监听 :8080；/healthz 公开，/api/v1/products 与 /api/v1/orders 需认证
go test ./...               # 覆盖 HTTP 冒烟、校验、模块 import 边界（由根模块 go test ./... 一并执行）
~~~

接口：

- `GET /healthz`（公开）
- `GET /api/v1/products`、`GET /api/v1/products/{id}`、`POST /api/v1/products`
- `GET /api/v1/orders`、`GET /api/v1/orders/{id}`、`POST /api/v1/orders`

`POST /api/v1/orders` 会通过注入的 `Catalog` 接口读取商品名称（已验证跨模块经接口协作，无内部包 import）。
