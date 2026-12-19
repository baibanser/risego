# 项目结构与装配

适用版本：v1.8.1+（risego）

## 模块用途
唯一装配点 bootstrap；模块按 docs/02 §8 组织并显式注册路由。包层级与新增抽象准入以 `docs/architecture-boundaries.md` 与 `docs/package-layers.json` 为准（模板只能 import core）；默认 API 路径以 `docs/04-数据库与ORM设计规范.md` §0.1 为准。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
func New() *risego.App {
	app := risego.New(risego.WithAddr(":8080"), risego.WithDB(db))
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(routes.Register)
	return app
}
```

## 模块生成与依赖边界（v1.7.24）
- `rise make:module <module>` 创建 `app/<module>/{controller,service,model,validate,routes}` 标准骨架；`rise make:crud <Name> --dir <module>` 将资源文件生成到模块目录，路由写入 `app/<module>/routes/<resource>.go`（`package routes`）。
- 依赖方向：`controller` → 本模块 `service`/`validate`/`model` + 框架包；`service` → 本模块 `model` + `app/common` + 框架包；`validate`/`model` → 框架/标准库；`routes` → 本模块 `controller` + 框架路由包。
- 模块 MUST NOT import 其他模块的 `controller`/`service`/`model`/`validate` 内部包；跨模块协作通过消费方定义的接口（`bootstrap` 注入实现）或 `app/common` 公共契约；事务边界保持在 `service` 层。
- 模块路由导出 `Register<Name>Routes(g, ctrl, auth)`，由 `bootstrap` 显式调用并传入认证包装（starter 为 `rootroutes.RequireAuth`）；生成器不会自动修改 `bootstrap/app.go` 或根 `routes/*.go`。
- `app/common` 只放跨模块复用模型/服务契约/支持代码，不提供 `controller`/`routes`，也不是 `make:module` 目标。
- 模板选择：`rise new` 默认 `minimal`（核心层：配置/数据库严格范围/基础中间件/healthz）；需要 OTEL/Metrics/Session/Redis/TokenAuth/CSRF/限流或页面时用 `--template api|web|admin`，三层说明见 docs/quickstart.md。
- 接线片段使用根/模块 `routes` 包别名（`rootroutes`/`approutes`）与 `rootroutes.RequireAuth`，生成器不修改 bootstrap、不生成共享聚合注册文件；`bootstrap/module_boundary_test.go` 自动守卫跨模块与模块内依赖方向。
- 模块配置固定 `config/<module>.yaml`，由 bootstrap 显式 `config.Load[ModuleConfig](moduleDir)`；env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`，与全局配置不隐式合并。
- CRUD 生成物（`rise make:crud`）：Service 在 `db.Transaction` 内完成 PUT/PATCH 更新与回查；BelongsTo 关系显式 `Preload`；生成无 DB 的 controller/routes 测试、`service/<table>_integration_test.go`（`-tags integration`）与 `database/migrations/migrations.go` 标记区登记（Starter bootstrap 注入 `cli.Options` 的 `Migrations` 字段）；响应 DTO 排除凭据敏感列；默认主键 int64，`make:crud --uuid` 生成 UUID 主键（`orm.UUIDModel`+`WithUUIDPK`+`ParamUUID`，ADR-071），`:nullable` 响应仍为值类型（可空 DTO 另立项）。模板规则另见 `docs/template/ai-rules.md`。
- `examples/multi-module` 默认内存后端快速测试，`NewWithDB` + `-tags integration` 演示 ORM/PostgreSQL 迁移与 HTTP 全链路。

## 常见反例
任何全局容器、init() 副作用、App 之外的全局单例（D03）。业务经 App 取 DB（App.DB 仅供框架内部）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./internal/scaffold . -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
