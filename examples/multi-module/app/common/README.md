# app/common

跨模块复用的模型、服务契约与支持代码集中在本目录（model/service/support）；
`common` 不是业务模块，不提供 controller/routes，不使用 `rise make:module common` 生成。
本示例中的跨模块协作契约定义在消费方 `app/orders/service` 的 `Catalog` 接口中，
并由 `bootstrap/app.go` 注入 `catalog` 服务实现。
