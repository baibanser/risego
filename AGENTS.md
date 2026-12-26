# AGENTS.md（RiseGo Framework 仓库指引，适用于所有 AI 代理）

## 0. AI 项目上下文入口（RG20-050）

- **先读 [`docs/ai-context.md`](docs/ai-context.md)**：首次阅读清单、使用框架 vs 贡献仓库路径、稳定 API/推荐/禁止项/验证命令与子目录规则地图。本文件与子目录 `AGENTS.md`（`.agents/skills/AGENTS.md`、`internal/templates/AGENTS.md`）是贡献仓约束；应用开发路径与任务操作以 `docs/ai-context.md` 及其链接为准。
- 权威优先级：`docs/01–06` > 已采纳 ADR > `api-surface.json`/`docs/04` §0.1 > 入口文档/Skills/示例；冲突时以前者为准并修文档。任何“已支持”表述须有实现/测试证据；规划能力标注“规划中/未实现”。

## 仓库布局
- 根包 `risego`：App/Context/Handler/Router；`errs` 第 0 层；组件包 database/orm/validate/cache/queue/session/auth/crypt/middleware/metrics/schedule/event/storage/mail/schema/migrate/paginate/cli。
- 设计文档 `docs/01–06`（中文，权威）+ `docs/adr/`；英文核心 `docs/en/`；性能 `docs/performance.md`；安全映射 `docs/security-checklist.md`。

## 强制规则（违反即 CI 失败）
1. 分层：`errs` 不依赖任何框架包；`tenant` 仅依赖标准库与 `errs`（不依赖其他框架包）；`database/orm/validate/cache/queue` 不依赖根包；`idempotency` 仅依赖 `errs/database`；`plugin/openapi` 单向依赖根包；根包不得反向依赖可选包（depguard）；框架包不得 import `app/...` 或 `examples/...`（`internal/archcheck`）。包分层以 `docs/package-layers.json` / `docs/architecture-boundaries.md` 为准；模板只能 import core。
2. 错误一律 `*errs.Error`；`errors.Is` 判定；禁止字符串比较；公开路径禁止裸 `errors.New/fmt.Errorf` 对外返回。
3. SQL 全参数化；标识符走白名单（勿绕过 quote/quoteQualified）。
4. 事务显式传参（D10）；事务闭包内禁用 db（WithTxGuard）。
5. 无全局容器/单例；`init()` 无副作用。
6. 金额禁 float（D18）；时间 UTC + timestamptz（D19）。
7. 公开 API 变更必须附 ADR（docs/adr/），CHANGELOG 标注 BREAKING。新增公开包/符号/Option 必须登记 `docs/package-layers.json`（或 symbol_exceptions）、附 ADR、默认关闭/行为不变并同步文档/Skills/示例；默认路径以 `docs/04-数据库与ORM设计规范.md` §0.1 为准。
8. 文档示例：含 `package ` 的 ` ```go ` 块由 doctest 编译；伪代码/片段必须用 ` ```text `。
9. 入门模板（ADR-067/087）：`rise new` 默认 `minimal`（仅核心层：只生成并加载 `config/database.yaml` 与最小 `.env.example`，`RISEGO_DATABASE_DSN` 启用数据库、`RISEGO_APP_ADDR` 可选，不生成 auth/cache/log/queue/session/app 配置）；进阶层用 `--template api|web|admin`（完整七件套配置模板）。三层说明与默认配置清单以 `docs/quickstart.md` 为准；各层导入/初始化/配置/资源关闭约定见 `docs/architecture-boundaries.md` §2.1；模板 `.go.tmpl` 只可 import core、Starter 传递闭包零 optional/professional（`internal/archcheck` 守卫）。修改模板后同步测试（scaffold/cmd/e2e）。
10. 多模块：`make:module`/`make:resource`（`make:crud` 兼容别名）自动创建并维护显式生成的 `app/<module>/module.go` 与 `bootstrap/modules_gen.go` 标记区（不修改 `bootstrap/app.go`/根 routes，不做运行时扫描或自动发现）；接线片段含根/模块 `routes` alias（`rootroutes.RequireAuth` / `approutes`）；模块配置固定 `config/<module>.yaml`（`config.Load[ModuleConfig](moduleDir)`；env `RISEGO_<MODULE大写>_<Go字段名大写>`，嵌套字段用 `_`，不与全局配置隐式合并）；`make:module`/`make:resource` 为不存在的新模块配置生成注释占位、已有配置不覆盖；跨模块生成相同默认路由路径 `/api/v1/<table>` 在写入前返回 `conflict`；Starter 生成 `bootstrap/module_boundary_test.go` 守卫依赖方向；`app/common` 只放跨模块公共契约；Quick Start 完整 CRUD + 分页路径见 `docs/quickstart.md` §1。
11. CRUD 生成物（`rise make:resource`，`make:crud` 兼容别名）：PUT 用 `UpdateFields`、PATCH 用 `orm.Optional`+`PatchOf`+`UpdatePatch`（三态校验，显式 null/空补丁 422），更新与回查在同一 `db.Transaction` 内；BelongsTo 显式 `Preload`；生成无 DB controller/routes 测试与 `service/<table>_integration_test.go`（`-tags integration`）；Starter 生成 `database/migrations/migrations.go` 并注入 `cli.Options.Migrations`，`make:resource` 维护标记区；响应 DTO 排除凭据敏感列；默认主键 int64，`make:resource --uuid`（兼容 `make:crud --uuid`）生成 UUID 主键（`orm.UUIDModel`+`WithUUIDPK`+`ParamUUID`，ADR-071）；`:nullable` 响应仍为值类型（可空 DTO 另立项）；规则另见 `docs/template/ai-rules.md`。
12. 应用目录布局：`bootstrap` 唯一装配点；`app/<module>/{controller,model,service,validate,routes}`、`app/command/{commands.go,<name>.go}`、`app/http/middleware/<name>.go`；跨模块协作经消费方接口注入或 `app/common`；`routes/` 薄接线；模板/示例见 `docs/02` §8、`examples/multi-module`；starter 默认 `minimal`，生产设施用 `--template api|web|admin`。
13. CLI 生成器扩展（ADR-079，RG20-038）：`rise make:resource` 为资源生成主入口（`make:crud` 兼容别名），`--auth=required|none` 默认 `required`（`--auth=none` 仅本地学习/原型，生成路由不接收认证包装且文件头带 `//rise:auth=none` 标记，`rise doctor --security` 扫描告警，禁止生产默认推荐），`--timestamps=laravel|tp51` 默认 `laravel`；单项 `make:model/service/controller/validate` 生成独立可编译最小骨架；`make:command <name>` 生成 `app/command/<name>.go` 并维护 `app/command/commands.go` 的 `<rise:commands>` 标记区（Starter bootstrap 经 `cli.Options.Commands: commands.All()` 显式注册，无 init/自动发现）；`make:middleware <name>` 生成 `app/http/middleware/<name>.go`（`func(next risego.Handler) risego.Handler`）；生成器只改自有文件/标记区，冲突/路径穿越/标记损坏整体回滚；`doctor` 校验 `bootstrap/modules_gen.go` 与 `app/<module>/module.go` 一致性及模板版本。

14. 模板（`view` + `paginate`，ADR-076/072）：显式路由/控制器仍用 `ctx.View`；`view` 支持 L2 子集（`switch/case/default`、`compare`、`range/in/notin/between/notbetween`、`volist offset/length/mod/empty`、`include var/value`），不新增 `{php}`/任意表达式/`raw`/`html`/通用 `template.HTML` 直通；分页 HTML 由 `paginate.Result.PageInfo` + `paginate.Links` 提供，Web/Admin Starter 经 `WithViewFuncs` 显式注册 `pagination`（`view` 不依赖 `paginate`）；模板与示例见 `docs/template/` 与 `docs/template/ai-rules.md`。

15. ORM 查询/软删除/Scope 辅助（ADR-077，RG20-035）：增量入口 `Builder.Value/Column`（`Field` 是选列 SQL、不可混用；`Column` 默认严格下需显式范围）、`Builder.Chunk`（主键 keyset、不得与 `Limit/Page/NoLimit` 混用、显式排序仅主键单列）、`OnlyTrashed`（仅软删模型、与 `Unscoped` 互斥、受保护不可被 `WhereOr` 绕过）、`Scope[T]`（普通 `func(*Builder[T])`，nil 忽略，无反射）与 `Repository.ForceDelete`（物理 DELETE、租户 fail-closed、Hooks、0 行 `ErrNotFound`）；普通 `Delete` 的软删除语义不变；`database.QueryBuilder.ScopeWhereCompare` 为受保护条件原语。细节见 docs/04 §5.10。

## 必须显式事务的场景（D10：`db.Transaction`，闭包内只用 `tx` 重建仓储/执行器）
- 多表或多步写入需原子提交（任一步失败整体回滚）。
- 业务写入 + `queue.DispatchTx`（Transactional Outbox；任务插入失败必须回滚业务行）。
- 幂等状态机 `idempotency.RunTx` 与业务回调同事务（见 `docs/idempotency.md`）。
- 原子读改写：库存/余额防超卖或超扣、乐观锁重试、`FOR UPDATE` 锁行后写。
- 需要随业务回滚的 `After*` 钩子写操作（钩子在事务执行器下运行）。
- 权威规则：`docs/04` §7、`docs/03` §11、`docs/queue-contract.md` §6、`docs/idempotency.md`。

## 生命周期与资源关闭（docs/02 §4–§5）
- `App.Shutdown` 只执行 HTTP 排空与已注册阶段 hook（AfterRequests → Scheduler → Queue → Flush → Close）；`WithDB` 只提供 readyz 与 StageFlush 前的 `WaitOnCommit`，不关闭 DB/Redis。资源关闭由 bootstrap 注册 `StageClose` hook；`queue:work`/`schedule:run` 默认独立进程由组件自身 `Run`/`WithShutdownTimeout` 排空。
- 进程内同时注册 Scheduler/Queue hook 时必须 cancel 并等待 `Run` 返回；组件 `WithShutdownTimeout` MUST 严格小于 `min(App 阶段预算, HookTimeout, 剩余 TotalTimeout)`。App 默认 `StageScheduler=15s`/`StageQueue=30s` 与组件默认 30s 不能直接组合，标准组合为 Runner 10s / Worker 20s；真实 PG/Redis/Queue/Scheduler 联动验收见 `lifecycle_integration_test.go`。

## 兼容层 / Deprecated 使用边界
- 禁用：`auth.SetCanFunc`、`auth.Can`、`middleware.RequirePermission`（旧 RBAC 路径）、`middleware.RequirePermissionWithPolicy(nil)`（nil 策略回退）。
- 仅旧 TP 迁移：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except`（返回 `any`，新代码用 `Bind`/DTO 与强类型读取器）。
- Deprecated/逃生口边界：`WithTemplates` 已标 Deprecated（v2.x 内保持兼容不删除、与 `WithViewConfig` 互斥、新代码用 `WithViewConfig`，后续 major 评审清退计划）；`Load*` 系列（`orm.LoadHasMany`/`LoadBelongsTo` 等）为高级手动预载，默认用 `With*` 声明式关系 + `Preload`。
- 实验性/受限：`plugin` 包标 `experimental` 且归属专业层，v2.x 内同样受 SemVer 门禁冻结；`experimental` 仅表示其接口设计仍可能在下一 major 调整。`rbac.NewStoreWithCache`、`queue.Backend.Complete`/`Fail` 为 Deprecated/受限接口，新代码使用推荐替代。

## 类型、时间、UUID、nullable 与查询边界
- 金额禁 `float32/float64`，使用 `decimal`/`pgtype.Numeric`（D18）；时间统一 UTC + `timestamptz`（D19）。
- 默认列名是 Laravel 风格 `created_at`/`updated_at`/`deleted_at`（非 TP5.1 列名），通过 `orm.New` 的 `RepositoryOption` 按仓储显式开启，不是全局/按模型隐式开关；TP5.1 旧表列名 `create_time`/`update_time`/`delete_time` 需显式 `orm.WithTP51Timestamps[T]()`（或 `--timestamps=tp51`）；读取时区按配置/驱动语义返回。
- UUID 主键：使用 `orm.UUIDModel` + `orm.WithUUIDPK[T]()`（数据库 `gen_random_uuid()` 生成并回填）；UUID/nullable 的响应 DTO 区分 NULL 与零值仍属后续事项，勿用裸零值猜测。
- nullable 列：读取用可空类型/`orm.Optional` 语义；PATCH 三态用 `orm.Null`/`orm.Some`/缺键，禁止用零值表达“显式 NULL”。
- PostgreSQL 类型（ADR-088）：`database.Scan/QueryAs` 与 ORM 支持 UUID→string、JSONB↔map[string]any、PG 数组（`[]any`）→Go 切片逐元素转换（失败不部分写入）、enum→string、`NUMERIC(38,18)` 精确文本/decimal、DATE/TIMESTAMPTZ UTC 微秒、NULL 可空；真实 PG 集成必须设置 `RISEGO_TEST_PG_DSN`，未设置跳过不计通过。
- 事务与 TP 列名重绑（ADR-096）：事务闭包内需要沿用外层仓储配置时用 `repo.WithExecutor(tx)`（自动继承全部 `RepositoryOption`，包括 `WithTP51Timestamps`/`WithUUIDPK`/租户/版本列）；父仓储非默认时间戳列在 Preload 时自动传递给未显式指定列名的子仓储。
- 查询严格范围（ADR-086）：库与 ORM 默认严格——顶层读未声明 `Limit/Page/NoLimit` 构建期返回 `invalid_argument`（0 SQL）；显式不限行用 `NoLimit()`；`Limit(0)`/非法分页报错；兼容逃生口 `database.WithoutRequireQueryLimit()` / `(*QueryBuilder).WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 已标 **Deprecated**（名称误导，仅恢复 `LIMIT 0` 空集而非无限读取，ADR-096），嵌入子查询/CTE/UNION 分支不放宽；`WithRequireQueryLimit`/`RequireQueryLimit` 可覆盖逃生口。默认路径唯一权威见 `docs/04` §0.1。

## 测试
- `go test ./... -race -count=1` 全绿；集成测试 `go test -tags integration ./...` 需要真实 PostgreSQL/Redis（`RISEGO_TEST_PG_DSN`/`RISEGO_TEST_REDIS_ADDR` 或本地默认 DSN）；`-short` 跳过 PG 测试，非 short 且无 PG 会失败（不会静默跳过）；Redis 集成测试在未设置地址/不可达时跳过；推荐使用专用测试库（如 `risego_gov_test`）避免污染开发库。
- 文档 Go 代码块门禁：`go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills`；修改文档示例必须可编译（示意片段用 `text`）。
- 修改模板后跑 `e2e_rise_test.go`（生成项目编译/测试/可运行）。
- 文档一致性/发布守卫：`go test ./cmd/rise -count=1`、`bash scripts/version-check.sh`、`mkdocs build --strict`。
- 应用侧 AI 资产（ADR-097）：`internal/templates/appskills/` 是随 `rise new` 交付给业务项目的 16 个 Skills 源文件（区别于服务框架仓库的 `.agents/skills/`）；每个「正确 API」的 ```go 块必须是完整含 `package` 的可编译包，且不得含框架维护者指令。修改后运行应用侧 `doctest`/`skillcheck` 与 `go test ./internal/scaffold -count=1`；用户升级框架后可用 `rise ai:sync` 同步。
- CLI 机器输出（ADR-097）：`rise new` / `make:*` / `doctor` / `docs` / `ai:sync` 均支持 `--json`，应用内建子命令 `route:list --json` 位于 `cli/cli.go`（不改动 `RouteInfo` tag）；改动 JSON 字段名需补测试并在 CHANGELOG 记录。
- AI 任务/示例：`bash scripts/ai-task-run.sh selfcheck --static`（无 PG）与 `--all`（T01–T03 需要 `RISEGO_TEST_PG_DSN`，缺失返回阻塞 2）；自检不写正式台账，正式结果只登记在 [`docs/ai-task-ledger.md`](docs/ai-task-ledger.md)，与采用台账 `docs/adopters.md` 分开。
- 示例与 AI 入口：[`examples/README.md`](examples/README.md)、[`docs/ai-tasks.md`](docs/ai-tasks.md)、[`docs/ai-task-ledger.md`](docs/ai-task-ledger.md)。

## 常用命令
```bash
go vet ./... && go test ./... -race -count=1
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills
go run ./internal/apisurface . api-surface.json && git diff --exit-code api-surface.json
go test ./internal/compatgate ./internal/apicheck ./internal/apisurface -count=1  # ADR-095 语义门禁与放行规则
go run ./internal/apisurface storage/s3 storage/s3/api-surface.json && git diff --exit-code storage/s3/api-surface.json
go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json,storage/s3/api-surface.json -version v2.1.4
go run ./internal/skillcheck -skills internal/templates/appskills -surface api-surface.json,storage/s3/api-surface.json -version v2.1.4  # 应用侧内置 Skills（随 rise new 交付）
go run ./internal/doctest -strict ./internal/templates/appskills
PATH="$HOME/go/bin:$PATH" golangci-lint run     # v2.16.0，根配置；CI quality 同口径
go test ./cmd/rise -count=1                     # docs_consistency 守卫
mkdocs build --strict
bash scripts/version-check.sh
bash scripts/release-check.sh --full
go tool govulncheck ./...
```
