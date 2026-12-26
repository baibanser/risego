# 项目结构与装配

适用版本：v2.0.0+（risego）

## 模块用途
唯一装配点 bootstrap；模块按 docs/02 §8 组织并显式注册路由。包层级与新增抽象准入以 `docs/architecture-boundaries.md` 与 `docs/package-layers.json` 为准（模板只能 import core）；默认 API 路径以 `docs/04-数据库与ORM设计规范.md` §0.1 为准。

## 正确 API（可编译示例由 doctest 编译，符号与接收者由 skillcheck 校验）
```go
package aicontext

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// NewApp 演示 bootstrap 唯一装配点：显式装配与中间件注册（无全局容器）。
func NewApp() *risego.App {
	app := risego.New(risego.WithAddr(":8080"))
	app.Use(middleware.RequestID(), middleware.Recover())
	return app
}
```

## 模块生成与依赖边界（v1.7.24）
- `rise make:module <module>` 创建 `app/<module>/{controller,service,model,validate,routes}` 标准骨架；`rise make:resource <Name> --dir <module>`（`make:crud` 兼容别名）将资源文件生成到模块目录，路由写入 `app/<module>/routes/<resource>.go`（`package routes`）。`make:resource` 支持 `--uuid`、`--auth=required|none`（默认 `required`；`minimal` 模板未装配认证中间件且未显式传 `--auth` 时前置拒绝并提示两条显式路径；显式 `--auth=none` 仅本地原型：路由不接收认证包装、文件头 `//rise:auth=none`，`rise doctor --security` 告警，禁止生产默认推荐）与 `--timestamps=laravel|tp51`（默认 laravel；tp51 生成 `create_time/update_time/delete_time` 列与仓储选项）。单项 `make:model/service/controller/validate` 生成不引用同层缺失文件的独立可编译最小骨架。
- 依赖方向：`controller` → 本模块 `service`/`validate`/`model` + 框架包；`service` → 本模块 `model` + `app/common` + 框架包；`validate`/`model` → 框架/标准库；`routes` → 本模块 `controller` + 框架路由包。
- 模块 MUST NOT import 其他模块的 `controller`/`service`/`model`/`validate` 内部包；跨模块协作通过消费方定义的接口（`bootstrap` 注入实现）或 `app/common` 公共契约；事务边界保持在 `service` 层。
- 模块路由导出 `Register<Name>Routes(g, ctrl, auth)`，由生成器自动登记到 `app/<module>/module.go` 并登记模块到 `bootstrap/modules_gen.go`（`bootstrap/app.go` 调用 `registerModules` 并传入认证包装，starter 为 `rootroutes.RequireAuth`）；生成器不会修改 `bootstrap/app.go` 或根 `routes/*.go`。
- `app/common` 只放跨模块复用模型/服务契约/支持代码，不提供 `controller`/`routes`，也不是 `make:module` 目标。
- 模板选择（ADR-067/087）：`rise new` 默认 `minimal`（核心层：仅生成并读取 `config/database.yaml` 与最小 `.env.example`——`RISEGO_DATABASE_DSN` 启用数据库，`RISEGO_APP_ADDR` 可选；不生成 auth/cache/log/queue/session/app 配置，不初始化租户/专业身份；默认严格范围/基础中间件/healthz）；需要 OTEL/Metrics/Session/Redis/TokenAuth/CSRF/限流或页面时用 `--template api|web|admin`（完整七件套配置模板）；三层说明与默认配置清单见 `docs/quickstart.md`，各层导入/初始化/配置/关闭约定见 `docs/architecture-boundaries.md` §2.1。
- 接线片段使用根/模块 `routes` 包别名（`rootroutes`/`approutes`）与 `rootroutes.RequireAuth`，生成器自动维护显式生成的模块入口/注册表（不修改 `bootstrap/app.go`、不做运行时扫描或共享聚合）；`bootstrap/module_boundary_test.go` 自动守卫跨模块与模块内依赖方向（模块根装配入口可 import 本模块子包）。
- 模板与分页（V2.0/ADR-076）：`view` 支持 L2 标签（`switch/case/default`、`compare`、`range/in/notin/between/notbetween`）、`volist` `offset/length/mod/empty` 与 `include var/value`（显式作用域）；分页 HTML 用 `paginate.Result.PageInfo(baseURL)` + `paginate.Links`（`BaseURL` 仅本地静态路径/查询，不要取请求 `URL.Path`，ADR-094），Web/Admin Starter 经 `WithViewFuncs` 注册 `pagination`（应用层组合，`view` 不依赖 `paginate`）；无 `raw`/`html` 或通用 `template.HTML` 直通，`WithTemplates` 保持 Deprecated 手工逃生口。
- 模块配置固定 `config/<module>.yaml`，由 bootstrap 显式 `config.Load[ModuleConfig](moduleDir)`；env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`（嵌套用 `_`），与全局配置不隐式合并；`make:module`/`make:resource` 生成注释占位但不覆盖已有配置。
- 跨模块生成同名资源（同一默认路由路径 `/api/v1/<table>`）在写入前返回 `conflict`；不同资源名共享唯一 `/api/v1` 分组与 `bootstrap/modules_gen.go` 显式登记，不做自动扫描。
- 默认 CRUD/分页路径以 `docs/04 §0.1` 为唯一权威，完整从零到 HTTP CRUD + 分页步骤见 `docs/quickstart.md §1`；`--auth=none` 仅本地原型（`doctor --security` 告警），`Load*`/`UpdateByID`/`Save`/`FromRules`/`WithTemplates`/`Raw` 等为进阶/迁移/逃生口。
- CRUD 生成物（`rise make:resource`，`make:crud` 兼容别名）：Service 在 `db.Transaction` 内完成 PUT/PATCH 更新与回查；BelongsTo 关系显式 `Preload`；生成无 DB 的 controller/routes 测试、`service/<table>_integration_test.go`（`-tags integration`）与 `database/migrations/migrations.go` 标记区登记（Starter bootstrap 注入 `cli.Options` 的 `Migrations` 字段）；响应 DTO 排除凭据敏感列；默认主键 int64，`make:resource --uuid`（兼容 `make:crud --uuid`）生成 UUID 主键（`orm.UUIDModel`+`WithUUIDPK`+`ParamUUID`，ADR-071），`:nullable` 响应仍为值类型（可空 DTO 另立项）。模板规则另见 `docs/template/ai-rules.md`。
- `rise make:command <name>` 生成 `app/command/<name>.go`（`*cobra.Command` 构造函数）并维护 `app/command/commands.go` 的 `<rise:commands>` 标记区，Starter `bootstrap.Execute` 经 `cli` 包的 `Options` 的 `Commands` 字段显式注册 `commands.All()`（无 init/全局自动注册）；`rise make:middleware <name>` 生成 `app/http/middleware/<name>.go`（`func(next risego.Handler) risego.Handler`），由应用在 `app.Use`/分组 `Use`/路由 `Use(...)` 显式挂载；生成器不修改 `bootstrap/app.go` 或根 routes，冲突/标记区损坏整体回滚。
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
