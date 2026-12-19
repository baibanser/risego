# RiseGo 快速开始（分层入门）

本文是 RiseGo 的三层入门入口：**基础层（默认 minimal）→ 进阶层（api/web/admin）→ 专业层（opt-in）**。
包级分层与新增抽象准入见 [`docs/architecture-boundaries.md`](architecture-boundaries.md) / [`docs/package-layers.json`](package-layers.json)；默认 API 入口唯一权威见 [`docs/04-数据库与ORM设计规范.md` §0.1](04-数据库与ORM设计规范.md)。

## 1. 基础层：默认 `minimal`

适合普通 CRUD/查询/分页/验证/响应与日常业务开发。

```bash
go install github.com/baibanser/risego/cmd/rise@v1.8.0
rise new myapp --module github.com/you/myapp   # 默认模板即 minimal（也可显式 --template minimal）
cd myapp
cp .env.example .env
go mod tidy
go run . serve
curl http://localhost:8080/api/v1/healthz
```

`minimal` 模板（ADR-067）只装配核心层：

- 配置 `config/database.yaml`（env `RISEGO_DATABASE_DSN` 覆盖）与 `database.WithRequireQueryLimit()` 严格读取范围（ADR-064）。
- 基础中间件：RequestID、AccessLog、Recover、SecurityHeaders、BodyLimit、CORS；`/api/v1/healthz`。
- 不包含 OTEL/Trace、Metrics、Session/Redis、TokenAuth、CSRF、RateLimit、模板页面等生产设施。
- 生成 CRUD 路由需在 `bootstrap/app.go` 显式构造 Service/Controller 并传入认证包装（默认 `rootroutes.RequireAuth` 拒绝未认证，返回 401）。

```bash
rise make:module billing                                   # 模块骨架与 bootstrap/module_boundary_test.go
rise make:crud User                                        # 生成 app/api/...（含 controller/routes 无 DB 测试）
rise make:crud Invoice --dir billing --field "title:string:64,price:decimal:12:2:default=0.00"
rise make:crud Session --uuid --field "title:string:64"   # UUID 主键（ADR-071；默认仍 int64）
```

生成项目自带 `database/migrations/migrations.go` 并由 bootstrap 注入 `migrations.All()`；`make:crud` 会自动维护迁移标记区并生成 `service/<table>_integration_test.go`（`-tags integration`）。

接线遵循 `app/<module>/routes/<table>.go` 顶部注释中的完整片段（`rootroutes`/模块 routes 别名与 `rootroutes.RequireAuth`）；生成器不自动修改 `bootstrap/app.go` 或根 `routes/`。模块配置固定 `config/<module>.yaml`，env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`，与全局配置不隐式合并（ADR-068）。

生成项目验证命令：

```bash
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run . route:list
go build ./...
```

可运行示例矩阵见 [examples/README.md](https://github.com/baibanser/risego/blob/main/examples/README.md)，按任务练习与验收见 [AI 开发任务](ai-tasks.md)，正式结果只登记在 [AI 任务结果台账](ai-task-ledger.md)（已有首轮 5 条开卷真实记录，未形成总体通过率结论）。

## 2. 进阶层：生产模板 `api` / `web` / `admin`

需要生产设施或页面时显式选择：

```bash
rise new myapp --template api     # 纯 JSON API + 生产设施
rise new myapp --template web     # api + 页面模板/静态资源
rise new myapp --template admin   # web + /admin 页面骨架
```

`api`/`web`/`admin` 模板包含：OTEL/Trace（`OTEL_EXPORTER_OTLP_ENDPOINT` 可选）、Metrics（`METRICS_TOKEN` 保护 `/metrics`）、Session 与 Redis Session（`REDIS_ADDR`）、TokenAuth（`RISEGO_AUTH_SECRET`）、CSRF、RateLimit、CORS、BodyLimit、SecurityHeaders、结构化日志配置（`config/log.yaml`）以及 web/admin 的 `view` 页面与静态资源。装配位置见生成项目的 `bootstrap/app.go` 与 README。

## 3. 专业层：显式 opt-in

以下能力默认关闭、需要显式 import/配置/注册，不在默认模板中：

- 多租户隔离：`tenant`、`orm.WithTenantColumn`/`WithTenantExempt`、`middleware.TenantFromClaim`/`RequireTenant`。
- 幂等与 Outbox：`idempotency`、`queue.DispatchTx`（关键持久事件 MUST 同事务）。
- 认证/治理扩展：`auth/rbac`、`auth/mfa`、`auth/oidc`、`audit`、`openapi`、`plugin`。
- 设施驱动/扩展：`crypt`、`event`、`mail`、`storage`/`storage/local`/`storage/s3`（独立 module）、`database/decimal`、`cache/{memory,redis,database}`、`session/database`、`queue/driver/redisbackend`、`schedule/pgrecorder`、`view/i18n`。

默认路径与高级替代见 `docs/04` §0.1；生命周期职责（App 不拥有/不自动关闭资源，Starter 注册 `StageClose`，队列/调度推荐独立进程）见 `docs/02` §4–§5。
