# 多模块示例（examples/multi-module）

演示 RiseGo 应用的多模块组织：`catalog` 与 `orders` 两个业务模块彼此不直接 import 对方内部包，
通过消费方接口 + `bootstrap` 显式注入协作；共享目录 `app/common` 只放跨模块公共内容。
示例默认使用内存仓储实现（不依赖数据库或外部服务，可直接运行与测试）；同时提供基于
PostgreSQL + 泛型 ORM 的可选后端与 `-tags integration` 集成测试。

## 目录结构

~~~text
examples/multi-module/
├── main.go
├── config/
│   ├── catalog.yaml        # catalog 模块配置示例（RISEGO_CATALOG_* 覆盖）
│   ├── orders.yaml         # orders 模块独立配置示例（RISEGO_ORDERS_* 覆盖）
│   └── database.yaml       # 可选 PostgreSQL 配置示例
├── bootstrap/
│   ├── app.go              # 唯一显式装配点：New（内存）/ NewWithDB（ORM）
│   ├── config_test.go      # 模块配置加载/覆盖测试
│   ├── app_test.go         # 未认证 401 / 认证后业务流程 / 校验失败
│   ├── app_pg_integration_test.go # -tags integration：迁移 + ORM + HTTP 全链路
│   └── module_boundary_test.go # 跨模块与模块内依赖方向守卫
├── database/migrations/    # catalog_products / multi_orders 迁移
├── routes/auth.go          # 共享 RequireAuth 认证包装
└── app/
    ├── common/README.md    # 共享层说明
    ├── catalog/
    │   ├── controller/     # DTO 响应，保持 HTTP JSON 稳定
    │   ├── model/          # orm.Model + db 标签/表名 catalog_products
    │   ├── service/        # 内存仓储 + NewProductServiceWithDB（ORM）
    │   ├── validate/
    │   └── routes/product.go
    └── orders/
        ├── controller/
        ├── model/          # orm.Model + 表名 multi_orders
        ├── service/        # 定义 Catalog 接口，由 bootstrap 注入 catalog 实现；支持 ORM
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
go run .                    # 内存仓储：监听 :8080；/healthz 公开，/api/v1/products 与 /api/v1/orders 需认证
go test ./...               # 覆盖 HTTP 冒烟、校验、模块配置、模块依赖方向（由根模块 go test ./... 一并执行）

# 本机 PostgreSQL 集成（迁移 + ORM + HTTP；复用 internal/testpg 隔离 schema）
RISEGO_TEST_PG_DSN='postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable' \
  go test -tags integration ./examples/multi-module/... -count=1
~~~

## 模块配置约定（ADR-068）

模块配置文件固定 `config/<module>.yaml`，由模块消费方定义类型并在 bootstrap 显式加载：

~~~text
type CatalogConfig struct {
    Currency     string        `yaml:"currency"`
    RefreshAfter time.Duration `yaml:"refresh_after"`
}
cfg, err := config.Load[CatalogConfig]("catalog", config.WithDir("config"))
~~~

- 环境变量覆盖按 Go 字段名大写：`RISEGO_CATALOG_CURRENCY` / `RISEGO_CATALOG_REFRESHAFTER`、`RISEGO_ORDERS_DEFAULTQUANTITY`（Go 字段名整体大写；嵌套字段用 `_` 连接）。
- 每个模块使用独立 `config/<module>.yaml`（示例含 `catalog.yaml` 与 `orders.yaml`）与独立 env 前缀（`RISEGO_CATALOG_*` / `RISEGO_ORDERS_*`），互不串扰；与全局基础设施配置（`database.yaml`/`auth.yaml` 等）不隐式合并；未知 YAML 字段在 `config.Load` 启动期报错。

接口：

- `GET /healthz`（公开）
- `GET /api/v1/products`、`GET /api/v1/products/{id}`、`POST /api/v1/products`
- `GET /api/v1/orders`、`GET /api/v1/orders/{id}`、`POST /api/v1/orders`

`POST /api/v1/orders` 会通过注入的 `Catalog` 接口读取商品名称（已验证跨模块经接口协作，无内部包 import）。

## 对应 AI 任务

- 模块化结构与边界：[T01-user-crud](../../docs/ai-tasks/T01-user-crud.md)（多模块/CRUD 目录与依赖方向参照）
- 任务集总入口：[docs/ai-tasks.md](../../docs/ai-tasks.md)；示例矩阵见 [examples/README.md](../README.md)
