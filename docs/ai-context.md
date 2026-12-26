# RiseGo AI 项目上下文入口（RG20-050）

> 本页是 AI 代理与维护者进入 RiseGo 仓库的**唯一导航入口**：先读本页，再按任务读取权威规范、ADR、Skills 与示例。本页不替代规范；发生冲突时以第 1 节的权威优先级为准，并回修文档。

## 1. 权威与能力证据优先级

1. `docs/01`–`docs/06`（产品/架构/API/数据库 ORM/实施质量/错误模型）是现行规范；
2. `docs/adr/`（已采纳 ADR）与 V2.0 历史规划/审计/契约记录（位于仓库外工作区，未随仓库版本化）中的裁决与取舍；
3. `api-surface.json`、`storage/s3/api-surface.json` 是公开稳定 API 的机器事实源（不包含未导出/已移除符号）；
4. `README.md`、`AGENTS.md`、`llms.txt`、Skills、示例是入口与操作指引，不得声明规范或 `api-surface.json` 不存在的 API；
5. **能力证据（ADR-081）**：文档/示例/Skills 中“已支持/可用/内置”的表述必须有实现与测试（或可重复验证）证据；未实现能力必须标注“规划中/未实现”并绑定台账任务，不得写入 Quick Start 作为可用路径。说明性伪代码标注 ` ```text `，可执行示例必须由 doctest 编译。

## 2. 使用与贡献分离（先选路径）

| 场景 | 首次阅读顺序 | 主要约束 | 验证方式 |
| --- | --- | --- | --- |
| **使用 RiseGo 开发应用** | `docs/quickstart.md` §1 → `docs/04` §0.1 → 对应 Skill（第 5 节）→ `examples/README.md` | 只调用 `api-surface.json` 中的稳定 API；使用推荐默认路径；不修改框架内部；遵循生成项目自带的 `AGENTS.md`（`CLAUDE.md` 亦指向它）与 `.agents/skills/` 应用技能 | 生成项目内：`gofmt -l .`、`go vet ./...`、`go test ./... -count=1`、数据层 `go test -tags integration ./... -count=1` |
| **贡献/维护 RiseGo 仓库** | `AGENTS.md` → `docs/architecture-boundaries.md` → `docs/package-layers.json` → 相关 `docs/01–06` 与 ADR → 目标代码/测试 | 根与子目录 `AGENTS.md` 强制规则；公开 API 变更须 ADR + `api-surface.json` + 文档/Skills/示例/CHANGELOG；模板只 import core | 第 4 节框架验证命令、文档门禁 |
| **维护 AI 任务与文档** | `docs/ai-tasks.md` → `docs/ai-task-ledger.md` → ADR-081/089（V2.0 历史任务台账位于仓库外工作区，未随仓库版本化） | 正式结果只登记在结果台账（与 `docs/adopters.md` 隔离）；开卷与盲测分栏；`selfcheck` 只校准夹具、不是任务结果；未运行/环境阻塞不计通过 | `bash scripts/ai-task-run.sh selfcheck --static`（PG 任务用 `--all` 并设置 `RISEGO_TEST_PG_DSN`）；文档门禁 |

## 3. 首次阅读清单

**使用框架开发应用（默认最小路径）**

1. `docs/quickstart.md` §1：从 `rise new` 到完整 CRUD + 分页（默认 `minimal` 模板）。
2. `docs/04-数据库与ORM设计规范.md` §0.1：默认路径唯一权威表（查询/写入/关联/事务/缓存会话）。
3. `docs/architecture-boundaries.md` §2/§2.1：三层能力与导入/初始化/配置/资源关闭约定。
4. 按任务选一个 Skill（如 `risego-project`/`risego-orm`/`risego-validation`/`risego-routing`/`risego-queue`）。
5. `examples/README.md` 找同场景可运行示例；完成前运行第 4 节应用验证命令。

**贡献 RiseGo 框架仓库**

1. `AGENTS.md` 与对应子目录 `AGENTS.md`（规则地图见第 5 节）。
2. `docs/architecture-boundaries.md` + `docs/package-layers.json`（分层/模板/新增抽象准入）。
3. 相关 `docs/01–06` 与 `docs/adr/ADR-*.md`（尤其改变默认行为、公开 API、模板、验证、ORM 时）。
4. 目标包源码、契约测试与 V2.0 历史任务/契约记录（仓库外工作区，未随仓库版本化）；实现后同步 `api-surface.json`、文档、Skills、示例与 CHANGELOG。
5. 运行第 4 节全部相关门禁；未运行的检查如实记录，不标通过。

## 4. 稳定 API、推荐路径、禁止项与验证命令

**稳定 API 事实源**：`api-surface.json`、`storage/s3/api-surface.json`、`docs/04` §0.1。新增/变更公开入口须 ADR、`docs/package-layers.json` 登记（或明确例外）与文档/Skills 同步。

| 领域 | 推荐/稳定入口 | 权威文档 / Skill |
| --- | --- | --- |
| 路由与资源 | 显式路由；`RouteOption`（`Use/RouteName/Where`）、`Router.Fallback`；资源路由 7 动作（可选 `Patch/Create/Edit`） | `docs/03` §7、ADR-074；`risego-routing` |
| 请求/响应/错误 | `ctx.Bind`/DTO、强类型读取器；`*errs.Error` 包络与 `errors.Is` | `docs/03`、`docs/06`；`risego-controller`/`risego-request` |
| 验证 | `validate:"..."` 主路径；TP 迁移用 `tp:"..."` 与 `FromRulesE`（`validate` 优先）；实例 `Validator`/`WithRule` | `docs/03` §9、ADR-075；`risego-validation` |
| ORM 读写/事务 | `Repository/Builder`：`Find/Query...Paginate`；PUT `UpdateFields`、PATCH `Optional+PatchOf+UpdatePatch`、差异 `UpdateChanged`；显式 `*database.Tx` | `docs/04` §0.1/§7；`risego-orm`/`risego-database` |
| 关联查询 | `WithBelongsTo/HasOne/HasMany/ManyToMany` + 显式 `Preload`；`Load*` 仅降级逃生口 | `docs/04` §5.7；`risego-orm` |
| 查询范围 | V2 默认严格：顶层读必须显式 `Limit/Page/NoLimit`；`NoLimit()` 唯一无限读取；`WithoutRequireQueryLimit` 仅 1.x 兼容恢复 `LIMIT 0` | `docs/04` §0.1/§4.2、ADR-086 |
| 队列/调度/幂等/缓存 | 关键持久事件同事务 `queue.DispatchTx`；普通任务 `DispatchDB`；幂等 `idempotency.RunTx`；HTTP 请求内 `ctx.Session()`/缓存 helper | `docs/queue-contract.md`、`docs/idempotency.md`、`docs/04` §0.1；对应 Skills |
| 模板/分页 | 显式路由用 `ctx.View`；L2 受限子集；分页 HTML 用 `paginate.Links`/`PageInfo`；`WithTemplates` 已 Deprecated，新代码 `WithViewConfig` | `docs/template/`、ADR-076/072；`risego-controller` |
| Session/Cookie | 安全默认（`__Host-`、Secure/HttpOnly/SameSite、缓冲 Header）；`Context.SetCookie/ClearCookie`；无全局 Facade | `docs/03`、ADR-082；`risego-cache-session` |
| CLI/生成器 | `rise make:module`/`make:resource`（`make:crud` 兼容别名）/`make:command`/`make:middleware`；`--auth` 默认 `required`，`--auth=none` 仅本地原型 | `docs/02` §8、ADR-079/085/087；`risego-project` |
| 配置 | `config.Load[T]`（YAML + `RISEGO_*` env 覆盖、未知字段/非法值 fail-fast）；启动最早 `config.LoadDotenv(".env")`（OS env 优先、`RISEGO_NO_DOTENV=1` 关闭）；minimal 仅 `config/database.yaml`；`config:check` 扫描实际 yaml 并支持 `--json` | `docs/quickstart.md`、`docs/architecture-boundaries.md` §2.1；`risego-project` |

**禁止/降级项（默认路径之外必须显式说明）**

- 金额使用 `float32/float64`（D18）；时间非 UTC 或未使用 `timestamptz`（D19）。
- 事务闭包内使用 `db`（`WithTxGuard` 检测 panic；须用 `tx` 重建仓储/执行器）。
- 依赖未声明读取范围静默返回 `LIMIT 0`（V2 已默认严格报错）；把 `WithoutRequireQueryLimit` 当无限查询开关（无限读取只能显式 `NoLimit()`）。
- 模板 import optional/professional 包；模板使用 `{php}`、任意表达式、`raw`/`html` 直通；`view` 依赖 `paginate`。
- 新代码使用已弃用/兼容入口：`WithTemplates`、`ctx.Input/All/Only/Except`（TP 迁移）、`auth.SetCanFunc`/`auth.Can`/`middleware.RequirePermission`、`RequirePermissionWithPolicy(nil)`、`Load*`（默认关系用 `With*+Preload`）、`UpdateByID`（PUT 用 `UpdateFields`）、`FromRules`（新代码用 `FromRulesE` 或 `validate` 结构体标签）。
- 未经 ADR 移除/改名公开导出符号或破坏签名兼容；未同步 `api-surface.json` 的新增 API。

**验证命令**

```bash
# 应用项目内（生成项目）
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
# 数据层真实 PostgreSQL（未设置 RISEGO_TEST_PG_DSN 时集成用例跳过，不计通过）
RISEGO_TEST_PG_DSN='postgres://user:pass@127.0.0.1:5432/app?sslmode=disable' go test -tags integration ./... -count=1

# RiseGo 框架仓库
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills ./internal/templates/appskills
go run ./internal/apisurface . api-surface.json
go run ./internal/apisurface storage/s3 storage/s3/api-surface.json
go test ./internal/compatgate ./internal/apicheck ./internal/apisurface -count=1
go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json,storage/s3/api-surface.json -version v2.1.4 -release-tag v2.1.3
go run ./internal/skillcheck -skills internal/templates/appskills -surface api-surface.json,storage/s3/api-surface.json -version v2.1.4 -release-tag v2.1.3
go run ./internal/apicheck -base <基线归档目录> -current .
go run ./internal/apicheck -base <基线归档目录>/storage/s3 -current storage/s3
go test ./cmd/rise -count=1
go test ./internal/archcheck ./internal/skillcheck ./internal/fieldmap -count=1
bash scripts/ai-task-run.sh selfcheck --static
```

## 5. AI 上下文与子目录规则地图

| 文件 | 作用 |
| --- | --- |
| `AGENTS.md` | 根强制规则（分层/错误/事务/默认路径/模板/CLI/测试命令），适用于所有 AI 代理 |
| `CLAUDE.md` | 指向 `AGENTS.md` 与本页的短入口 |
| `docs/ai-context.md` | 本页：首次阅读、使用/贡献路径、稳定 API/禁止项/验证命令、规则地图 |
| `docs/ai-tasks.md` / `docs/ai-task-ledger.md` | AI 开发任务集入口与正式结果台账（与 `docs/adopters.md` 隔离） |
| `.agents/skills/AGENTS.md` | Skills 编写规则（结构、版本、说明与可执行示例分离、门禁） |
| `internal/templates/AGENTS.md` | Starter/生成器模板规则（core-only、分层配置、闭包守卫与测试同步） |
| `internal/templates/starter/AGENTS.md.tmpl`、`CLAUDE.md.tmpl` | `rise new` 生成的应用级 AI 规则文件模板（面向业务项目，不含框架维护指令） |
| `internal/templates/appskills/` | 随 `rise new` 交付到应用 `.agents/skills/` 的 16 个应用侧 Skills（`package` 完整可编译示例；由 `doctest -strict` 与 `skillcheck` 双重门禁） |
| `internal/templates/**` | 模板实现；修改后同步 scaffold/e2e/文档 |
| `llms.txt` | 站点与 API 面索引（AI 站点抓取入口） |

**Skills 分层（仓库维护 vs 应用交付）**：仓库 `.agents/skills/` 的 16 个 Skill 面向 RiseGo 框架仓库贡献者（含框架测试/元数据同步规则）；`rise new` 交付到应用项目的 16 个 `.agents/skills` 来自 `internal/templates/appskills/`，只包含应用开发默认路径与完整可编译 `package` 示例。升级依赖后运行 `rise ai:sync` 同步应用技能（`AGENTS.md`/`CLAUDE.md` 仅缺失时补齐，加 `--force` 才覆盖本地修改）。下表为仓库侧 16 个 Skills 清单（符号由 `internal/skillcheck` 对照 `api-surface.json` 校验）：

- `risego-project`：装配点、Starter 分层、模块与生成器、模板配置边界
- `risego-routing`：显式路由/分组/Fallback/RouteOption/资源路由
- `risego-controller`：控制器/Handler/View/响应
- `risego-request`：请求读取/Bind/校验入口/Hook 替代位置
- `risego-validation`：`validate`/`tp`/`FromRulesE`/实例 `Validator`
- `risego-database`：QueryBuilder、严格范围、事务、迁移 Lock
- `risego-orm`：Repository/Builder、软删/租户/Hooks、关联与查询辅助
- `risego-cache-session`：缓存与 Session/Cookie 安全默认
- `risego-auth`：TokenAuth/JWT/RBAC 边界与 fail-closed
- `risego-queue`：Outbox `DispatchTx`/Worker/关闭与故障恢复
- `risego-schedule`：调度器与任务注册
- `risego-storage-mail`：存储/邮件可选设施的显式装配
- `risego-observability`：日志/Metrics/Trace/生命周期
- `risego-deployment`：配置、进程模型、停机预算与发布门禁
- `risego-plugin`：插件边界与扩展
- `risego-testing`：单测/集成/Race/文档示例测试

**迁移与弃用入口**：TP5.1 全栈迁移见 `docs/migration/tp51-to-risego.md`；v1.x → v2.0 见 `docs/migration/v1-to-v2.md`；集中弃用/兼容/逃生口表见 `docs/migration/README.md`；模板语法对照见 `docs/template/migration-thinkphp51.md`。

## 6. 文档、示例与 Skills 维护门禁（RG20-051/055，ADR-062/072/081/089）

- 新增或修改公开 API：先 ADR，再更新实现/测试、`api-surface.json`、`docs/package-layers.json`、相关 docs/Skills/示例与 CHANGELOG；`docs_consistency`、doctest、skillcheck 全绿。
- 文档 Go 代码块必须可编译（` ```go ` 含 `package` 声明），说明性片段使用 ` ```text `；Skills 中“正确 API”可为完整可编译 ` ```go ` 示例或 ` ```text ` 说明，禁止不可编译的 ` ```go ` 块。
- 每个 Skill 必须包含 `## 模块用途`、`## 正确 API`、`## 常见反例`、`## 参考` 与 `适用版本：vX.Y.Z+`；新增 Skill 必须同步到本页第 5 节与 `llms.txt`/README 入口。
- 示例可运行性由 `examples/README.md`、doctest 与 CI 门禁保证；新增示例需登记到示例矩阵与相应 AI 任务映射（RG20-061）。
- 本页变更不替代 ADR：涉及权限/默认行为/公开 API 的变更按第 1 节优先级走 ADR 与评审。
