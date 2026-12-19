# AGENTS.md（RiseGo Framework 仓库指引，适用于所有 AI 代理）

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
9. 入门模板：`rise new` 默认 `minimal`（仅核心层）；进阶层用 `--template api|web|admin`。三层说明以 `docs/quickstart.md` 为准；修改模板后同步测试（scaffold/cmd/e2e）。
10. 多模块：`make:module` 不修改 bootstrap、不生成共享聚合文件；接线片段含根/模块 `routes` alias（`rootroutes.RequireAuth` / `approutes`）；模块配置固定 `config/<module>.yaml`（`config.Load[ModuleConfig](moduleDir)`；env `RISEGO_<MODULE大写>_<Go字段名大写>`，不与全局配置隐式合并）；Starter 生成 `bootstrap/module_boundary_test.go` 守卫依赖方向；`app/common` 只放跨模块公共契约。
11. CRUD 生成物（`rise make:crud`）：PUT 用 `UpdateFields`、PATCH 用 `orm.Optional`+`PatchOf`+`UpdatePatch`（三态校验，显式 null/空补丁 422），更新与回查在同一 `db.Transaction` 内；BelongsTo 显式 `Preload`；生成无 DB controller/routes 测试与 `service/<table>_integration_test.go`（`-tags integration`）；Starter 生成 `database/migrations/migrations.go` 并注入 `cli.Options.Migrations`，`make:crud` 维护标记区；响应 DTO 排除凭据敏感列；默认主键 int64，`make:crud --uuid` 生成 UUID 主键（`orm.UUIDModel`+`WithUUIDPK`+`ParamUUID`，ADR-071）；`:nullable` 响应仍为值类型（可空 DTO 另立项）；规则另见 `docs/template/ai-rules.md`。
12. 应用目录布局：`bootstrap` 唯一装配点；`app/<module>/{controller,model,service,validate,routes}`；跨模块协作经消费方接口注入或 `app/common`；`routes/` 薄接线；模板/示例见 `docs/02` §8、`examples/multi-module`；starter 默认 `minimal`，生产设施用 `--template api|web|admin`。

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
- Deprecated/逃生口边界：`WithTemplates` 已标 Deprecated（1.x 保留、与 `WithViewConfig` 互斥、新代码用 `WithViewConfig`，v2.0 清退候选）；`Load*` 系列（`orm.LoadHasMany`/`LoadBelongsTo` 等）为高级手动预载，默认用 `With*` 声明式关系 + `Preload`。
- 实验性/受限：`plugin` 包不承诺 1.x 稳定；`rbac.NewStoreWithCache`、`queue.Backend.Complete`/`Fail` 为 Deprecated/受限接口，新代码使用推荐替代。

## 类型、时间、UUID、nullable 与查询边界
- 金额禁 `float32/float64`，使用 `decimal`/`pgtype.Numeric`（D18）；时间统一 UTC + `timestamptz`（D19）。
- TP5.1 时间戳（`created_at`/`updated_at`/`deleted_at`）通过 `orm.New` 的 `RepositoryOption` 按仓储显式开启，不是全局/按模型隐式开关；读取时区按配置/驱动语义返回。
- UUID 主键：使用 `orm.UUIDModel` + `orm.WithUUIDPK[T]()`（数据库 `gen_random_uuid()` 生成并回填）；UUID/nullable 的响应 DTO 区分 NULL 与零值仍属后续事项，勿用裸零值猜测。
- nullable 列：读取用可空类型/`orm.Optional` 语义；PATCH 三态用 `orm.Null`/`orm.Some`/缺键，禁止用零值表达“显式 NULL”。
- 查询严格模式：`database.WithRequireQueryLimit()` / `orm.WithRequireQueryLimit[T]()` 为 opt-in；新 Starter（`minimal`）默认开启，顶层读必须 `Limit/Page/NoLimit`。默认路径唯一权威见 `docs/04` §0.1。

## 测试
- `go test ./... -race -count=1` 全绿；集成测试 `go test -tags integration ./...` 需要真实 PostgreSQL/Redis（`RISEGO_TEST_PG_DSN`/`RISEGO_TEST_REDIS_ADDR` 或本地默认 DSN）；`-short` 跳过 PG 测试，非 short 且无 PG 会失败（不会静默跳过）；Redis 集成测试在未设置地址/不可达时跳过；推荐使用专用测试库（如 `risego_gov_test`）避免污染开发库。
- 文档 Go 代码块门禁：`go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills`；修改文档示例必须可编译（示意片段用 `text`）。
- 修改模板后跑 `e2e_rise_test.go`（生成项目编译/测试/可运行）。
- 文档一致性/发布守卫：`go test ./cmd/rise -count=1`、`bash scripts/version-check.sh`、`mkdocs build --strict`。
- AI 任务/示例：`bash scripts/ai-task-run.sh selfcheck --static`（无 PG）与 `--all`（T01–T03 需要 `RISEGO_TEST_PG_DSN`，缺失返回阻塞 2）；自检不写正式台账，正式结果只登记在 [`docs/ai-task-ledger.md`](docs/ai-task-ledger.md)，与采用台账 `docs/adopters.md` 分开。
- 示例与 AI 入口：[`examples/README.md`](examples/README.md)、[`docs/ai-tasks.md`](docs/ai-tasks.md)、[`docs/ai-task-ledger.md`](docs/ai-task-ledger.md)。

## 常用命令
```bash
go vet ./... && go test ./... -race -count=1
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills
go run ./internal/apisurface . api-surface.json && git diff --exit-code api-surface.json
go run ./internal/apisurface storage/s3 storage/s3/api-surface.json && git diff --exit-code storage/s3/api-surface.json
go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json,storage/s3/api-surface.json -version v1.8.1
PATH="$HOME/go/bin:$PATH" golangci-lint run     # v2.16.0，根配置；CI quality 同口径
go test ./cmd/rise -count=1                     # docs_consistency 守卫
mkdocs build --strict
bash scripts/version-check.sh
bash scripts/release-check.sh --full
go tool govulncheck ./...
```
