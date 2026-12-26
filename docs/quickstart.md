# RiseGo 快速开始（分层入门）

本文是 RiseGo 的三层入门入口：**基础层（默认 minimal）→ 进阶层（api/web/admin）→ 专业层（opt-in）**。

> 更多入口：[按任务指南](guides/README.md)（按业务任务选路径）· [参考手册](reference/README.md)（规范/契约条款）· [迁移与弃用](migration/README.md)（TP5.1 → RiseGo、v1.x → v2.0 与集中弃用表）。
包级分层与新增抽象准入见 [`docs/architecture-boundaries.md`](architecture-boundaries.md) / [`docs/package-layers.json`](package-layers.json)；默认 API 入口唯一权威见 [`docs/04-数据库与ORM设计规范.md` §0.1](04-数据库与ORM设计规范.md)。

## 1. 基础层：默认 `minimal`

适合普通 CRUD/查询/分页/验证/响应与日常业务开发。

### 1.1 从零到完整 CRUD + 分页（5 步）

```bash
# 1) 生成默认 minimal 项目（生产设施用 --template api|web|admin）
rise new mycrud --module github.com/you/mycrud
cd mycrud && cp .env.example .env && go mod tidy
# 编辑 .env：至少配置 RISEGO_DATABASE_DSN=postgres://...（应用启动时自动加载 .env，OS 环境变量优先）

# 2) 生成资源（自动维护 app/billing/module.go 与 bootstrap/modules_gen.go）
#    默认 --auth=required；--auth=none 仅本地学习/原型（文件头 //rise:auth=none，doctor --security 告警）
rise make:resource Invoice --dir billing --auth=none \
  --field "title:string:64,price:decimal:12:2:default=0.00"

# 3) 迁移建表（生成项目 migrations.All() 已注入 bootstrap）
go run . migrate

# 4) 启动（模块路由经 bootstrap/modules_gen.go 自动登记）
go run . serve

# 5) 另一终端验证完整 CRUD + 分页（响应为统一包络）
curl -s -X POST http://127.0.0.1:8080/api/v1/invoice -H 'Content-Type: application/json' -d '{"title":"A","price":"12.34"}'
curl -s 'http://127.0.0.1:8080/api/v1/invoice?page=1&per_page=15'
curl -s http://127.0.0.1:8080/api/v1/invoice/1
curl -s -X PUT http://127.0.0.1:8080/api/v1/invoice/1 -H 'Content-Type: application/json' -d '{"title":"A2","price":"9.50"}'
curl -s -X PATCH http://127.0.0.1:8080/api/v1/invoice/1 -H 'Content-Type: application/json' -d '{"title":"A3"}'
curl -s -i -X DELETE http://127.0.0.1:8080/api/v1/invoice/1
```

- `.env` 由生成的 `bootstrap.New` 在启动最早阶段显式加载（进程 OS 环境变量优先，不覆盖已有变量；`RISEGO_NO_DOTENV=1` 可关闭），`rise doctor` 与 `config:check` 共用同一解析语义。
- 生成器会自动创建 `config/billing.yaml` 注释占位（不覆盖已有模块配置）；模块配置 `config/<module>.yaml` 与 env `RISEGO_<MODULE大写>_<Go字段名大写>`（嵌套用 `_`）由模块消费方在 bootstrap 显式加载，不与全局配置隐式合并。
- 默认路径唯一权威：`docs/04-数据库与ORM设计规范.md` §0.1；其他入口如 `Load*`/`WithAutoPreload`、`UpdateByID`/`UpdateByIDs`、`Save`、`FromRules`、`WithTemplates`（Deprecated 手工逃生口）、`Raw`/`QueryAs` 等属于进阶/迁移/逃生口，不进入默认 Quick Start。
- `--auth=none` 仅本地原型；生产使用默认 `required` 并由 `--template api` 配置 `RISEGO_AUTH_SECRET`（TokenAuth）或按业务装配 Session/RBAC。

### 1.2 基础层模板与生成器

```bash
go install github.com/baibanser/risego/v2/cmd/rise@v2.1.5
rise new myapp --module github.com/you/myapp   # 默认模板即 minimal（也可显式 --template minimal）
cd myapp
cp .env.example .env
go mod tidy
go run . serve
curl http://localhost:8080/api/v1/healthz
```

`minimal` 模板（ADR-067）只装配核心层：

- 仅生成 `config/database.yaml` 与最小 `.env.example`（不生成未读取的 app/auth/cache/log/queue/session 配置模板）；数据库默认严格读取范围（ADR-064/086）：未声明 `Limit/Page/NoLimit` 的顶层读查询构建期报错，显式无限读取用 `NoLimit()`，1.x 兼容逃生口 `database.WithoutRequireQueryLimit()` 仅恢复 `LIMIT 0`。
- 基础中间件：RequestID、AccessLog、Recover、SecurityHeaders、BodyLimit、CORS；`/api/v1/healthz`。
- 不包含 OTEL/Trace、Metrics、Session/Redis、TokenAuth、CSRF、RateLimit、模板页面等生产设施。
- 生成 CRUD 路由由生成器自动登记到 `app/<module>/module.go` 与 `bootstrap/modules_gen.go`（不修改 `bootstrap/app.go`/根 `routes/`）；默认通过 `rootroutes.RequireAuth` 要求认证，未装配认证中间件时返回 401。

**minimal 默认配置清单（RG20-011/ADR-087）**

| 配置项 | 必填 | 默认/来源 | 说明 |
| --- | --- | --- | --- |
| 数据库 DSN | 启用数据库/迁移/`/readyz` 时必填 | `RISEGO_DATABASE_DSN`（覆盖 `config/database.yaml` 的 `dsn`） | 仅此一项即可启用数据库能力；未配置时以无数据库模式启动（`/healthz` 可用） |
| 监听地址 | 可选 | `RISEGO_APP_ADDR=:8080`（兼容旧 `APP_ADDR` 回退） | 默认监听 `:8080` |
| 数据库连接池 | 可选 | `RISEGO_DATABASE_MAXCONNS=20`、`RISEGO_DATABASE_MINCONNS=2` | 也可写在 `config/database.yaml` 的 `max_conns`/`min_conns`（env 优先） |
| Auth/Session/Redis/CSRF/限流/Metrics/OTEL/日志配置/页面 | 生产建议 | 使用 `--template api`、`web` 或 `admin` | `minimal` 不生成对应配置文件/wiring；`api`/`web`/`admin` 生成完整七件套配置与对应 `.env.example` 变量 |

模板与配置一致性：生成项目的 `bootstrap/app.go` 只通过 `config.Load[T]("...")` 读取实际生成的配置文件；`minimal` 只读取 `database`，`api/web/admin` 读取 `database`、`log`、`auth` 并保留 app/cache/queue/session 配置模板供接入。自动化守卫见 `internal/scaffold/template_files_test.go` 与 `internal/archcheck/closure_test.go`；各层导入/初始化/配置/资源关闭约定见 `docs/architecture-boundaries.md` §2.1。

```bash
rise make:module billing                                   # 模块骨架与 bootstrap/module_boundary_test.go
rise make:resource User --auth=none                         # minimal 未装配认证：--auth 须显式二选一（本地原型 none；生产改用 --template api 或显式 required 并装配认证中间件）
rise make:resource Invoice --dir billing --auth=none --field "title:string:64,price:decimal:12:2:default=0.00"
rise make:resource Session --uuid --auth=none --field "title:string:64" # UUID 主键（ADR-071；默认仍 int64）
rise make:resource LegacyInvoice --dir billing --auth=none --timestamps=tp51 --field "title:string:64" # TP5.1 时间戳列
rise make:command sync                                     # app/command/sync.go + commands.All()
rise make:middleware Audit                                 # app/http/middleware/audit.go
```

`make:resource` 是文档与示例推荐主入口；`make:crud` 保留为兼容别名（共享实现与参数）。`make:module` 与 `make:resource` 可任意顺序：已由 rise 生成的模块骨架文件幂等跳过/补齐，用户手写文件仍 `conflict` 拒绝覆盖。单项 `make:model/service/controller/validate` 生成可独立编译的最小骨架（不引用不存在的同层文件），完整 CRUD 请使用 `make:resource`。
生成项目自带 `database/migrations/migrations.go` 并由 bootstrap 注入 `migrations.All()`；`make:resource` 会自动维护迁移标记区并生成 `service/<table>_integration_test.go`（`-tags integration`）。`--auth` 默认 `required`；`--timestamps=laravel|tp51` 默认 `laravel`（`tp51` 生成 `create_time/update_time/delete_time` 列与仓储选项）。`make:command` 生成的命令登记在 `app/command/commands.go` 的 `commands.All()`，Starter `bootstrap.Execute` 通过 `cli.Options.Commands` 显式注册；`make:middleware` 生成 `func(next risego.Handler) risego.Handler` 骨架。

接线由生成器自动维护：资源注册写入 `app/<module>/module.go` 标记区，模块登记写入 `bootstrap/modules_gen.go` 标记区（`bootstrap/app.go` 在 `app.Routes` 中调用 `registerModules`）；生成器不修改 `bootstrap/app.go` 或根 `routes/`。路由文件顶部注释保留完整片段（`rootroutes`/模块 routes 别名与 `rootroutes.RequireAuth`）供手工接线参考。模块配置固定 `config/<module>.yaml`，env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`，与全局配置不隐式合并（ADR-068）。

> **minimal 认证前置校验与本地原型入口**：`minimal` 不装配 TokenAuth/Session，默认 `--auth=required` 的 CRUD 路由经 `rootroutes.RequireAuth` 要求已认证主体（`c.User() == nil` 时返回 401）。为避免静默生成全 401 路由，在 `minimal` 项目执行 `make:resource` 时若未显式传入 `--auth`，生成器会在写入前拒绝并给出两条显式路径：① 本地学习/原型显式 `--auth=none`（生成路由不接收认证包装、文件头带 `//rise:auth=none` 标记，`rise doctor --security` 扫描告警；**仅限本地原型，禁止生产使用**）；② 生产路径改用 `--template api` 并配置 `RISEGO_AUTH_SECRET`，或显式 `--auth=required` 自行装配认证中间件。生成器不会自动修改 `bootstrap/app.go` 或根 `routes/`。

生成项目验证命令：

```bash
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run . route:list          # 机器/AI 读取可加 --json：go run . route:list --json
# 生成的项目已自带 AGENTS.md、CLAUDE.md 与 .agents/skills/（16 个应用开发技能）；框架升级后执行 rise ai:sync 同步
# 环境/配置/安全体检支持 --json：rise doctor --json；应用内建命令 config:check/migrate:status/queue:failed/queue:retry/view:check/view:list 也支持 --json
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

`api`/`web`/`admin` 模板包含：完整七件套配置模板（`config/{app,auth,cache,database,log,queue,session}.yaml`）与对应 `.env.example` 变量；OTEL/Trace（`OTEL_EXPORTER_OTLP_ENDPOINT` 可选）、Metrics（`METRICS_TOKEN` 保护 `/metrics`）、Session 与 Redis Session（`REDIS_ADDR`）、TokenAuth（`RISEGO_AUTH_SECRET`）、CSRF、RateLimit、CORS、BodyLimit、SecurityHeaders、结构化日志配置（`config/log.yaml`）以及 web/admin 的 `view` 页面与静态资源。装配位置见生成项目的 `bootstrap/app.go` 与 README。

## 3. 专业层：显式 opt-in

以下能力默认关闭/默认不装配、需要显式 import/配置/注册（包级分层见 `docs/package-layers.json`，装配状态以 `symbol_exceptions` 与模板表为准）：

- 多租户隔离：`tenant` 底层包归 core 但默认关闭，隔离能力（`orm.WithTenantColumn`/`WithTenantExempt`、`middleware.TenantFromClaim`/`RequireTenant`）属专业层、显式 opt-in。
- 幂等与 Outbox：`idempotency` 属专业层；`queue.DispatchTx` 是 core 包能力，但队列设施在 `minimal` 中未装配，接入队列后关键持久事件 MUST 同事务。
- 认证/治理扩展：`auth/rbac`、`auth/mfa`、`auth/oidc`、`audit`、`openapi`、`plugin`。
- 设施驱动/扩展：`crypt`、`event`、`mail`、`storage`/`storage/local`/`storage/s3`（独立 module）、`database/decimal`、`cache/{memory,redis,database}`、`session/database`、`queue/driver/redisbackend`、`schedule/pgrecorder`、`view/i18n`。

默认路径与高级替代见 `docs/04` §0.1；生命周期职责（App 不拥有/不自动关闭资源，Starter 注册 `StageClose`，队列/调度推荐独立进程）见 `docs/02` §4–§5。
