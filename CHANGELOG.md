# Changelog

本项目遵循 SemVer；v0.x 期间 minor 允许破坏性变更，需在此标注 `BREAKING` 与迁移说明。

## [v2.1.6] — 2026-12-26 官方示例按 v2.1.5 推荐默认路径重建

> 本版仅重建官方示例与示例文档，框架公开 API 与行为与 `v2.1.5` 完全一致（`api-surface.json` 无 diff）；示例统一对齐 v2.1.5 的推荐默认路径与现行 ADR 契约。

### Added

- **blog-api 严格配置与可切换缓存**：`config.LoadDotenv(".env")` 启动最早加载；`app/auth/cache/database/queue/view` 六份配置由 `config.Load[T]` 严格加载并登记 `cli.Options.ConfigSchemas`；`cache.driver` 支持 `memory`（默认）与 `redis`，队列配置转换为 `queue.NewWorker` 选项；数据库与 Redis 客户端经 `app.OnShutdown(risego.StageClose, ...)` 显式释放；新增 `routes/openapi.go` 显式登记 `/openapi.json`。
- **multi-module 模块级配置与可选 ORM**：`examples/multi-module/config/catalog.yaml`、`orders.yaml`、`database.yaml` 按 `config.Load` 加载，配置 DSN 时启用 PostgreSQL + ORM 仓储，未配置时保持内存仓储；`New` 返回 `(*risego.App, error)`，数据库在 `StageClose` 关闭。
- **示例矩阵补录**：`examples/README.md` 补入 `snippets/request`、`snippets/lifecycle` 与 T10 模板 L2 参照，更新重建后的推荐验证命令。

### Changed

- **基础设施双链与生命周期契约**：`blog-api` 改用 `app.UseInfrastructure` 装配 `RequestID`/`AccessLog`/`Recover`/`SecurityHeaders`/`BodyLimit`，事务内仓储统一经 `repo.WithExecutor(tx)` 重建；模板示例同步 `UseInfrastructure` 装配；插件示例遵循 `Register` 不调用 `app.Routes`、单次 `app.Routes` 组合插件路由与 `Dependent` 依赖拓扑排序（ADR-102）。
- **idempotency 示例改用框架可选包**：以 `idempotency.Run/RunTx`、`HashRequest`、`WithScope`、`Cleanup` 替代手写幂等状态机，覆盖载荷冲突、失败回滚与并发重放（ADR-047）。
- **文档口径对齐**：示例 README 去除过时版本/ADR 编号与已弃用 API 表述，补充配置与装配说明；`examples/blog-api/.risego-version` 与版本声明同步 `v2.1.6`。

### Fixed

- 修复 `blog-api` 全新数据库上 `migrate` 子命令因装配期无条件执行种子而失败的问题（种子仅经 `db:seed` 执行）。
- 修复示例中使用旧 RBAC/TP 兼容入口与 `FromRules` 等已弃用路径的问题，全部切换至推荐默认路径。

### 升级说明

- 无框架公开 API 或行为变更；`examples/multi-module/bootstrap.New` 属于示例应用内部函数，签名由 `*risego.App` 调整为 `(*risego.App, error)`，示例调用方改用 `Run()` 或处理错误。
- 重建后的示例验证命令：`go test -short ./examples/... -count=1`、`go test ./internal/examplecheck -count=1`、`gofmt -l .`、`go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills ./internal/templates/appskills`。

## [v2.1.5] — 2026-12-26 替代发布：修复 v2.1.4 的 CI 门禁

> `v2.1.4` tag 已推送但远端 Actions `quality` 与 `cross-platform (macOS)` 的 `Unit tests` 失败（新增用例 `migrate/review_v213_test.go`）。按“标签只增不改”政策不移动 `v2.1.4`，由 `v2.1.5` 替代发布；功能、公开 API 与 `v2.1.4` 相同，仅修复测试隔离与 `-short` 门禁。

### Fixed

- 修复 `TestReviewV213StatusMissingTableReadOnly` 的 `information_schema.tables` 查询未按 `current_schema()` 过滤，导致 `go test ./...` 并发执行多包 PostgreSQL 测试时误统计其他 schema 的 `rise_migrations` 表。
- 修复 `TestReviewV213MultiSearchPathSingleVersionTable` 的目录查询未限定被测 `schemaA`/`schemaB`、且未遵循 `-short` 跳过语义，导致 macOS `-short` 作业连接本地 PostgreSQL 失败、Linux CI 误统计其他并发测试 schema 的版本表。

## [v2.1.4] — 2026-12-26 综合评审治理（ADR-100/101/102/103）

> 本版汇总三轮审查治理：数据层专项与复审残余（ADR-100/101）、架构/性能/统一性（ADR-102）、四维正确性/安全/性能/可维护性（ADR-103）。公开 API 仅纯增量新增，无移除/签名变更；行为收紧与迁移说明见各节。

### 四维评审治理（正确性/安全/性能/可维护性，ADR-103，基于 review-2026-12-26-correctness-security-perf-maint.md）

> 公开 API 仅纯增量新增 `(*auth.Principal).ClearContext(context.Context) context.Context` 与 `auth/mfa` 的 `AttemptLimiter`（`NewAttemptLimiter`/`Validate`/`Allow`/`Reset`）；无移除/签名变更。行为收紧与迁移说明见下方。

#### Added

- **主体上下文清除（SEC-02，ADR-103）**：新增 `(*auth.Principal).ClearContext(ctx) context.Context`（写入匿名主体）；`Context.SetUser(nil)` 或切换到非 `WithContext` 自定义主体时清除旧 `Principal`，`auth.CurrentUser`/`auth.Can` 不再残留旧权限。
- **MFA 内置失败限流器（SEC P3 注记，ADR-103）**：新增 `mfa.NewAttemptLimiter(maxFailures int, window, lockout time.Duration) (*AttemptLimiter, error)` 与 `(*AttemptLimiter).Validate/Allow/Reset`，提供按 key 的滑动窗口失败计数、达阈值锁定、成功清零与 4096 条目上限（内存单实例；多实例配合共享限流/`LoginRateLimitDual`）。
- **回归测试**：`review_csp_maint_test.go`、`auth/oidc/review_csp_maint_test.go`、`auth/oidc/review_csp_maint_internal_test.go`、`auth/mfa/review_csp_maint_test.go`、`schedule/review_csp_maint_test.go`、`session/review_csp_maint_test.go`、`auth/rbac/review_csp_maint_internal_test.go`、`middleware/review_csp_maint_test.go` 覆盖本轮全部缺陷。

#### Changed

- **OIDC 重定向与签名校验（SEC-01 + P3，ADR-103）**：`Exchange` 使用不跟随重定向的专用客户端（令牌端点 3xx 视为失败，不再向跨源目标重发 `client_secret`/`code`/`code_verifier`）；通用重定向策略限制目标与初始请求同源（scheme+host+port）；`verifySignature` 校验 ES256/384/512 与 P-256/P-384/P-521 曲线匹配；`matchKey` 单密钥兜底分支复用 `Use`/`Alg` 过滤。
- **Context 身份统一与恢复语义（SEC-02/COR-01/PERF-01，ADR-103）**：`SetUser`/`SetTenantID` 经统一 helper 更新内嵌 Context 并标记请求上下文待同步；`Request().Context()` 改为惰性物化（`Request()` 时每请求至多一次 `req.WithContext`），合并 Trace/RequestTimeout/身份/TokenAuth 多层写入；`SetContext.restore` 只撤销临时 deadline/span 并保留内层身份与租户且不触发请求拷贝。业务代码改写 context 应使用 `SetContext`/`SetUser`/`SetTenantID`。
- **MFA 重放防护（SEC-03/SEC-04，ADR-103）**：ReplayGuard key 改为域分离 SHA-256 hex 摘要（不含明文 TOTP secret）；重放 TTL 按命中 counter 的最后可接受时刻 `(counter+Skew+1)*Period` 计算（最小 1s），覆盖完整 Skew 窗口；`mfa.Validate` 保持无状态，同时新增 `mfa.NewAttemptLimiter` 内置失败计数/锁定校验器（内存单实例，多实例配合共享限流）。
- **调度停机/取消契约（COR-02/COR-03，ADR-103）**：`waitTasks` 在宽限期满取消任务后再做同长度硬等待，仍超时返回 `timeout` 错误（不退出任务 goroutine 仍在后台运行）；`RunOnce` 任务 ctx 继承调用方取消（`Run` 保持排空解耦）；`examples/snippets/lifecycle` 的 `AttachScheduler` 与 `docs/02` 展示 StageScheduler hook 返回 `runner.Run(ctx)` error 进入 App shutdown 错误汇总。
- **兼容缓存与压缩（PERF-02/MAIN-04，ADR-103）**：`rbac.NewStoreWithCache` 内部缓存增加 4096 条目上限与过期清理，get/put 均返回/存储切片副本；`Compress` 不再压缩 `206 Partial Content`，已存在 `Vary: Accept-Encoding`（或 `*`）时不重复追加。
- **门禁脚本（MAIN-01/MAIN-02，ADR-103）**：`coverage-check.sh` 临时文件改用 `mktemp` + `trap`；`bench-check.sh` 去掉 `|| true`/`2>/dev/null` 吞错，`go test` 失败直接终止且不回退静态基线，配对基线缺新增基准时打印 `SKIP` 而非跨机静态比对，本地默认优先同机 `HEAD` 配对（`--static` 强制静态基线），顶部注释补齐 `allocs/op`。
- **文档与状态口径（MAIN-04，ADR-103）**：修正 `CHANGELOG` 中 `SetBodyLimit` 的 `412/413` 笔误为 `413`；同步 `docs/02`、`docs/03`、`docs/performance.md`、`docs/manual/17`、`docs/security-checklist.md`、`docs/adr/README.md` 与 `api-surface.json`；`.golangci.yml` 启用 `funlen`/`gocyclo` 存量基线天花板（600 行/250 语句/复杂度 100）；`auth.Can`/`SetCanFunc`/`RequirePermission` 弃用注释补充跨 App 策略串扰警告。

#### Fixed

- 修复 OIDC `Exchange` 遇跨源 307/308 将 `client_secret`、`code`、`code_verifier` 重发至第三方 origin 的凭证泄露。
- 修复 `SetUser(nil)` 后 `c.User()==nil` 但 `auth.Can(c, ...)` 仍按旧 Principal 放行旧权限。
- 修复 `SetUser`/`SetTenantID` 未同步 `Request().Context()` 导致 handler 内标准 ctx 丢失用户/租户，以及 `RequestTimeout`/`Trace` 的 `restore` 抹掉内层身份/租户。
- 修复 MFA ReplayGuard 明文 secret 入键、重放 TTL 短于 Skew 接受窗口导致可重放、亚秒 `Period` 除零 panic。
- 修复 `schedule.Runner` 任务忽略取消时 `shutdownTimeout` 失效永久阻塞、`RunOnce` 不响应调用方 ctx 取消。
- 修复 `SetBodyLimit` 对恰好等于上限的已读请求体误报 413、`Session.Set` 对外部 Store 的 nil `Values` 赋值 panic。
- 修复基础设施端点（`/healthz`、`/readyz`、`/metrics`）405 兜底误走业务全局链（如全局 `TokenAuth` 将 `POST /metrics` 变成 401 而非 405）。

#### 升级说明

- 行为收紧：OIDC 令牌端点不再跟随重定向，discovery/JWKS 仅允许同源重定向；`mfa.Config.Period` 必须为 ≥1s 整秒值（`TOTP` 返回 `invalid_argument`，`Validate` 返回 `false`）；ReplayGuard key 格式变为 64 位 hex 摘要（旧共享存储中的明文 key 不兼容，升级后可自然过期）。
- 行为变化：`SetContext.restore` 保留内层写入的身份/租户；`schedule.RunOnce` 任务 ctx 随调用方取消；任务忽略取消且超过「宽限+硬等待」后 `Run`/`RunOnce` 返回 `timeout` 错误；`Compress` 跳过 206；基础设施端点 405 不再经业务链。
- 兼容性：`rbac.NewStoreWithCache` 仍为弃用兼容接口（现并发安全有界，返回副本），新代码请使用 `rbac.NewStore` 实时查库或自管共享失效。

### 架构/性能/统一性综合审查治理（ADR-102，基于 review-2026-12-26-arch-perf-consistency.md）

> 公开 API 仅纯增量新增：`(*App).UseInfrastructure`、`(*Context).SetBodyLimit`、`(*Context).SetContext`、`(*auth.Principal).WithContext`；既有签名不变。行为收紧与迁移说明见下方。

#### Added

- **中间件双链（P1-1/P2-1，ADR-102）**：新增 `(*App).UseInfrastructure` 装配基础设施全局链（RequestID/AccessLog/Metrics/Trace/Recover/SecurityHeaders/CORS/BodyLimit 等），与 `App.Use` 业务全局链分离；保留端点 `/healthz`、`/readyz` 与自鉴权 `/metrics` 仅应用基础设施链，不再被全局 `TokenAuth`/`RateLimit`/`Session`/`CSRF` 拦截。Starter `api/web/admin` 与 `minimal` 模板同步按双链装配。
- **请求级 Context 控制（P2-4/P2-6）**：新增 `(*Context).SetContext(ctx) func()`（同步替换内嵌 Context 与 `Request().Context()` 并恢复）与 `(*Context).SetBodyLimit(n int64) error`（记录最严请求体上限、统计已读字节，预解析后仍返回 413 口径）。`RequestTimeout`/`Trace` 使用 `SetContext` 并在返回时恢复；`BodyLimit` 统一经 `SetBodyLimit`，不再依赖中间件顺序。
- **路由隔离基准（P3-6）**：新增 `BenchmarkRouteMatchContext` 隔离测量路由匹配 + Context 构造/缓冲写出（约 0.78µs、5 allocs/op）。
- **回归测试**：根包 `review_arch_perf_test.go`、`middleware/review_arch_perf_test.go`、`middleware/review_trace_test.go` 与 config 用例覆盖本轮全部缺陷。

#### Changed

- **响应缓冲与错误契约（P2-2/P2-7）**：`Response.Abandon` 与错误包络写出清理实体头（`Content-Length`/`Content-Encoding`/`Transfer-Encoding`/`ETag`/`Content-Range`/`Content-MD5`/`Digest`），保留 `Set-Cookie`/`Retry-After`/CORS/安全头；`Compress` 不再因 `err != nil` 跳过，覆盖已映射 JSON 错误包络并保持 `Vary: Accept-Encoding`，跳过已有 `Content-Encoding` 的响应。
- **SSE 协议安全（P2-3）**：`SSEWriter.Event` 将 `data` 中 CRLF/裸 CR 归一为 LF 后逐行写 `data:`；`event` 名称中的 CR/LF 替换为空格，防止字段/事件注入。
- **统一性小契约（P3-1~P3-4）**：`SetUser`/`SetTenantID` 原子同步 `auth.WithUser`/`tenant.WithID`；内存限流 `Retry-After` 按令牌缺口计算（与 Redis 版一致）；405 `Allow` 头按 `Where` 过滤候选并包含自动承接的 `HEAD`；`LoadDotenv` 支持引号值后行尾注释并校验非法尾随内容，`config.Check` 拒绝空/含路径分隔符配置名。
- **插件路由组合（P2-8）**：按 ADR-102 修订 ADR-021/手册 16/示例/Skills：插件 MUST NOT 在 `Register` 内调用 `app.Routes`，路由通过导出函数在 bootstrap 唯一一次 `app.Routes` 中组合；`Plugin.Version()` 明确为展示/诊断字段（不校验 SemVer）。
- **资源与文档门禁（P3-5/P3-6）**：`Router.Static`/`Group.Static` 在 StageClose 关闭 `os.Root`；`WithMaxUpload(<=0)` 构造期 panic；`scripts/bench-check.sh` 覆盖数据层/根包 HTTP·路由/view 模板共 15 项并同时校验 `ns/op` 与 `allocs/op`，修正 15%/count 注释；`perf.yml` 周任务以最新 release tag 为配对基线；`coverage-check.sh` 支持公开子包聚合并新增 `auth/oidc`/`auth/rbac`/`auth/mfa` 单列基线；同步 docs/02、docs/03、performance、coverage、manual 14/16/17 与 Skills。

#### Fixed

- 修复开启全局 JWT 后 `/healthz`/`/readyz` 探针 401，以及 Starter `/metrics` 合法 `METRICS_TOKEN` 被全局 JWT 拦截。
- 修复错误覆盖成功响应时 `Content-Length` 截断错误包络、`ETag` 残留与 `Content-Encoding` 错配。
- 修复 SSE 裸 CR/换行导致事件类型被覆写或注入额外事件。
- 修复 `RequestTimeout`/`Trace` 在 `next` 返回后残留已取消/span Context，且 `Request().Context()` 无法感知 deadline。
- 修复 CSRF/表单预解析早于 `BodyLimit` 时绕过上限、`Compress` 漏压错误体、405 索引忽略 `Where` 且 `Allow` 漏 `HEAD`、`.env` 引号值行尾注释误报，以及静态目录句柄仅依赖 GC 回收。

#### 升级说明

- 行为收紧：`/healthz`、`/readyz`、`/metrics` 不再经过 `App.Use` 业务全局链；若依赖全局鉴权保护 `/metrics`，请在处理器内自行鉴权或改用其他路径；基础设施中间件请迁至 `App.UseInfrastructure`。
- 行为收紧：`WithMaxUpload(n <= 0)` 由静默回退默认改为构造期 panic；405 `Allow` 头在支持 `GET` 时同时列出 `HEAD`；`Where` 约束不匹配的路径对任意方法均返回 404（不再误报 405）。
- 行为变化：SSE `event` 换行清洗与 `data` CR 归一；错误响应清理旧实体头；`Compress` 压缩映射后的 JSON 错误包络；内存限流 `Retry-After` 由整窗口改为按令牌缺口计算；静态目录在 `App.Shutdown` 后不可访问。
- 插件：`Register` 内调用 `app.Routes` 的写法须迁移为导出路由函数并在 bootstrap 唯一 `app.Routes` 中组合。

### 数据层专项审查治理（ADR-100/101，基于 review-2026-12-26-v2.1.3-db.md 与 db-rereview.md）

> 公开 API 仅纯增量新增（`database.UpsertOption` / `database.WithConflictWhere` / `(*database.QueryBuilder).UpsertWithOptions` / `(*database.QueryBuilder).ScopeWhereRaw` / `(*orm.Builder).UpsertWithOptions`）；行为收紧项见升级说明。

#### Added

- **Upsert 冲突目标谓词（U-02）**：`database.UpsertOption`、`database.WithConflictWhere(where, args...)`、`(*database.QueryBuilder).UpsertWithOptions` 与 `(*orm.Builder).UpsertWithOptions`，谓词支持 `?` 参数绑定，适配官方 CRUD 软删除部分唯一索引（`deleted_at IS NULL`）。未显式传谓词遇 42P10 且目录中存在唯一匹配 `conflictCols` 的部分唯一索引时（仅非事务执行器 `*DB`）自动推断谓词重试一次；仍无法匹配或事务执行器（`*Tx`，PG 中 42P10 已中止当前事务）返回 `conflict`(409) + `Meta.sqlstate=42P10` 并提示显式使用 `WithConflictWhere`（ADR-100/101）。
- **受保护原生 scope 原语（O-01）**：`(*database.QueryBuilder).ScopeWhereRaw(raw, args...)`（`?` 绑定、空片段拒绝），用于 ORM UUID composite keyset 游标等受保护条件。
- **队列并发安全（Q-01）**：`PostgresBackend.RequeueExpired` 使用 `FOR UPDATE` 行锁 + `DELETE ... RETURNING` 驱动的数据修改 CTE（批上限 500），多实例并发不再重复归档毒任务或多次累加 `attempts`。
- **覆盖率回归测试**：为 ADR-100 新增的 9 个 `wrapKeep` 组件补充确定性用例，并补齐 `migrate` 校验/关闭连接池错误分支用例，消除 `schedule`/`session`/`migrate` 分项覆盖率棘轮回归。

#### Changed

- **事务与 ORM 分页（S-01/O-01）**：`DB.Raw`/`DB.QueryRaw` 纳入 `WithTxGuard`；`CursorPaginate`/`Chunk` 的 keyset 条件进入受保护 scopes（`WhereOr` 无法绕过），keyset 排序/比较列使用主表限定名（Join 下无主键歧义）；Join 下 `CursorPaginate`/`Chunk` 必须显式 `Field` 主表列，未显式选列返回 `invalid_argument`（避免默认 `SELECT *` 同名列覆盖模型主键与游标静默错页，ADR-101）。
- **错误模型统一（U-01/S-03）**：`errs.NewError` 对已知框架通用/组件码未显式 `WithStatus` 时使用统一默认状态（`invalid_argument` 422 / `not_found` 404 / `unauthorized` 401 / `forbidden` 403 / `conflict` 409 / `rate_limited` 429 / `timeout` 504 / `client_closed` 499 / `payload_too_large` 413 / `cache.miss` 404 / `db.*` 409），未知码仍默认 500；`database` 映射 `57014`→`timeout`(504)、`42P10`→`conflict`(409)；`DB.Ping`/`WithRetry`/`Acquire` 返回标准 `*errs.Error`；cache/session/migrate/auth/rbac/pgrecorder/Redis 驱动补充上下文时保留已标准化 `*errs.Error` 的 Code/Status（取消/超时 499/504）。
- **迁移健壮性（M-01/M-02/P3-B）**：只读 `migrate.Status` 不再持排他 advisory 锁、不执行建表 DDL、缺表返回全部未应用；首次解析并固定唯一版本表 schema（多段 `search_path` 复用已有可见 `rise_migrations` 所在 schema），消除双版本表遮蔽；`StatusRow.AppliedAt` 改为 UTC RFC3339Nano；迁移锁等待取消/超时分别映射 `client_closed`(499)/`timeout`(504)。
- **标识符与 Schema（P3-A）**：`database` 表名/Join 表名最多两段（`schema.table`）、写路径列键强制单段（`a.b` 构建期 `invalid_argument`）；`schema` 表名（`Create/DropTable/AddColumn/ForeignKeys`）最多两段；`Column.Default` 数字字面量要求至少一个数字位且拒绝前导零裸数字（`"-"`/`"+"`/`"-."` 安全加引号，`"007"` 保留前导零）。
- **观测与性能（P3-B/P3-C）**：`sqlOp` 解析 `WITH` 主语句与写 CTE（写 CTE 不再记 `select`）；queue/postgres、cache/database、session/database、auth/rbac 改经 `QueryObserved/ExecObserved` 携带固定表名标签；session `LoadVersion`、cache `Get/Exists/Incr`、rbac 查询改 `Rows.Scan` 避免 map 物化分配；`UpdateByIDs/DeleteByIDs` 钩子路径按主键 `IN` 批量预取存在行（消除 2N 次 SELECT+写往返，非事务部分写入语义不变）；`database` 使用 `slices.Sort` 与内建 `min`；`InsertAll` 文档注明非事务分块不保证原子性。
- **跨驱动一致性（P3-D）**：`AcquireLock`/`ExtendLock` 在 redis/memory/database 与 `cache.Lock` 统一最小锁 TTL 为 1ms（子毫秒 `invalid_argument`）；`ReleaseLock` 冲突状态随默认码映射为 409；ORM 软删除/恢复在存在时间戳列时同步刷新 `updated_at`（TP5.1 为 `update_time`）。
- **文档与 Skills**：`docs/04`、`docs/06`、`docs/observability.md`、`docs/db-dialects.md`、`README.md`、`llms.txt`、`.agents/skills/` 与 `internal/templates/appskills/` 同步 ADR-100/101 契约；`api-surface.json` 重新生成。

#### Fixed

- 修复 `WithDebugTxGuard` 被 `db.Raw`/`db.QueryRaw` 绕过导致事务回滚后写入仍落库；修复 `observedRows.Err()` 在 `Close` 前吞掉 `Scan` 错误、`database.Scan`/`orm.Get` 外泄裸错误；修复 D18 仅检查非指针 float 导致 `*float32`/`*float64` 绕过校验；修复迁移多段 `search_path` 产生双份版本表与 `migrate:status` 被迁移锁卡死；修复热路径观测表标签为空与写 CTE 操作类型误报。
- 复审残余项（ADR-101）：修复事务内普通 `Upsert` 遇 42P10 仍尝试同事务目录查询（必然 25P02）并掩盖真实原因，改为直接返回带显式 `WithConflictWhere` 提示的冲突错误；修复 Join 未显式 `Field` 时 `CursorPaginate`/`Chunk` 因 `SELECT *` 同名列覆盖主键导致静默错页，改为 `invalid_argument`；修复带钩子 `UpdateByIDs`/`DeleteByIDs` 预取 map 键未按主键类型归一导致 SQL 相等的 UUID 大小写变体/`[]byte` 入参被静默跳过（同时统一批处理去重键归一）。

#### 升级说明

- 行为收紧：ORM 模型 `*float32`/`*float64` 字段构造期拒绝；`database` 写操作列键含点号或表名超过两段改报 `invalid_argument`；`schema` 三段表名构造期 panic；`Column.Default("007")` 输出字符串默认值 `'007'`；软删除/恢复刷新 `updated_at`。
- 行为收紧（ADR-101）：Join 下 `CursorPaginate`/`Chunk` 未显式 `Field` 主表列由默认 `SELECT *` 改为 `invalid_argument`，请补 `Field("主表.id", ...)`；事务内普通 `Upsert` 配部分唯一索引（42P10）不做自动谓词推断，请改用 `UpsertWithOptions(..., database.WithConflictWhere(...))`。
- 错误契约：已知通用码未显式 `WithStatus` 默认 HTTP 状态不再一律 500（如需特殊状态请显式传入）；上层组件不再把 `client_closed`/`timeout`/`conflict` 降级为 `internal_error`；42P10 由 500 改为 `conflict`(409)。
- 迁移：`StatusRow.AppliedAt` 格式改为 UTC RFC3339Nano；已存在双版本表的库需人工确认/合并版本表；`RequeueExpired` 单批最多处理 500 条过期任务。
- 缓存锁：memory/database 驱动 `ttl < 1ms` 由成功改为 `invalid_argument`（与 Redis 对齐）。

## [v2.1.3] — 2026-12-26 替代发布：补齐 v2.1.2 覆盖率棘轮回归测试

> `v2.1.2` tag 已推送但远端 CI `quality` 作业因分项覆盖率棘轮回归失败（`config 82.16% < 83.4%`、`cli 77.96% < 79.3%`、`migrate 84.49% < 85.0%`）。按“标签只增不改”政策不移动 `v2.1.2`，由 `v2.1.3` 替代发布；功能、公开 API 与 `v2.1.2` 相同，仅补齐上述三包的确定性回归测试。

### Fixed

- 补齐 `config` 纯函数测试（`.env` 解析/BOM/export/引号转义/非法键与未闭合引号/行尾注释分支）。
- 补齐 `cli` 问题信封与 `view:list --json` 空模板信封测试（`CheckEnv`、`config:check --json`、`view:list --json`）。
- 补齐 `migrate` 选项/版本表 DDL 与回滚前双向 checksum 校验拒绝分支测试。

## [v2.1.2] — 2026-12-26 数据层专项审查与复审治理（ADR-098/099）

> 基于 `review-2026-12-25-db-orm.md` 的整改；公开 API 仅纯增量新增，行为收紧项在升级说明中列明。

### Added

- **迁移安全入口**：`migrate.FreshWithOptions`、`migrate.RollbackWithOptions`、`migrate.AllowLegacyChecksum()`；CLI `migrate`/`migrate:fresh` 补齐 `--allow-destructive`，`migrate:rollback`/`migrate:fresh` 新增 `--allow-legacy-checksum`。
- **JSON 路径文本 API**：`WhereJSONTextPath`/`OrJSONTextPath`（database 与 orm 透传），用于显式按文本（字典序）比较数字形态字符串。
- **迁移 checksum v2**：`v2:<sha256>` 覆盖 Up+Down（域分离、长度前缀）；版本表 `checksum` 扩为 `VARCHAR(128)` 并兼容旧记录升级。
- **观测行生命周期**：查询返回的 Rows 在 EOF/`Err`/`Close` 时统一收尾 span、耗时指标与慢日志，行迭代阶段的约束错误/死锁/超时不再漏记。

### Changed

- **迁移 `Rollback/Fresh` 先完整预检**：执行任何 Down 前一次性校验目标批次存在性、可逆性、checksum、Up/Down 构建与破坏性门禁；`Fresh` 允许重跑已应用过的 `_destructive` 迁移，仅待应用的破坏性迁移需要显式允许。
- **软删除进入受保护 scope 层**：`WhereOr`/`WhereOrGroup`/`Scope` 无法再绕过默认软删除；`Unscoped()` 只移除软删除条件并保留租户隔离。
- **写路径 fail-closed**：`Update/Delete/Increment/Decrement/Upsert` 携带 `Limit/Page/NoLimit/OrderBy/Join/GroupBy/Having/Distinct/Field/行锁` 返回 `invalid_argument`（此前被静默忽略并放大写范围）。
- **JSONPath 类型语义**：`WhereJSONPath`/`OrJSONPath` 对数值类型与数字形态字符串按数值比较（仅匹配 JSON number），bool 按布尔比较，其他字符串按文本比较；需要文本字典序请改用 `WhereJSONTextPath`/`OrJSONTextPath`。
- **分组与聚合**：`GroupBy().Count()` 统计分组数（子查询投影固定为分组键）；`Sum/Avg/Max/Min` 遇到分组、HAVING、DISTINCT、Limit/Page、ORDER BY、Field、行锁返回 `invalid_argument`。
- **缓存锁命名空间隔离**：锁物理键改为 `__risego:lock:<key>`，普通缓存数据方法拒绝 `__risego:` 保留前缀；`cache/database` 锁迁入独立 `rise_cache_locks` 表；旧 `lock:*` 普通缓存键继续合法。
- **观测与错误契约**：`DB/Tx.QueryObserved/ExecObserved`、`CompoundQuery.Query`、`Raw/QueryRaw` 等公开路径统一返回 `*errs.Error`；查询耗时/错误纳入行迭代阶段。
- **ORM 时间戳与标识符**：`Create` 仅补零值时间戳；`UpdateByID/UpdateByIDs` 钩子路径的 `AfterUpdate` 可读到与库一致的 `updated_at`；列名不再接受 `a.b` 形式。
- **Schema 列定义**：`Column` 持有列索引，`Nullable/Unique/Default/Comment` 顺序无关；列级 `Index()` 复用安全索引命名（63 字节截断+哈希、剥离 schema 前缀）；`Default` 对字符串安全转义并允许连字符；列长度/精度与 `AddColumn` 片段前置校验。
- **一致性收口**：OnCommit worker 随 `DB.Close()` 停止；`Page` 偏移溢出与 `0`/负数游标拒绝；重复 `WithPreloader` 名称报错；`Scan` 嵌入深度 >2 报错；Schema 列名参数拒绝 `a.b` 形式；`Scan`/`Values` 错误计入查询观测；DSN 显式 `pool_*` 参数在 Options 零值时生效；集成测试改用 `testpg` 隔离 schema 并关闭连接池。

### Fixed

- 修复 `Fresh` 丢失 `AllowDestructive`、先删除全部表后报错不重建的数据丢失风险。
- 修复修改已应用迁移 `Down` 可绕过 checksum 删除无关表的问题。
- 修复 `ScopeWhere` 单独用于 `Update/Delete` 被误判为无条件写操作 panic 的问题。
- 修复观测入口返回裸 pgx 错误、行迭代错误与耗时漏记、OnCommit worker 泄漏等契约/资源问题。

### 升级说明（数据层）

- 升级后首次 `Rollback/Fresh` 前请执行一次 `migrate` 将旧 checksum 升级为 v2（或显式传 `--allow-legacy-checksum`/`AllowLegacyChecksum()`，仅校验 Up）；旧记录升级前已被篡改的 Down 无法追溯。
- 写操作依赖 `Limit/Page/OrderBy` 被忽略的代码会改为 `invalid_argument`，请改用子查询/CTE 选出主键再写。
- 以数字形态字符串做 JSONPath 数值比较的调用现在按数值语义并只匹配 JSON number；需要字符串字典序请改用 `WhereJSONTextPath`/`OrJSONTextPath`。
- 缓存 key 不得以 `__risego:` 开头；滚动升级期间旧版本 `lock:*` 锁与新版本 `__risego:lock:*` 互不可见，升级前应排空持锁任务。
- `cache/database` 升级后首次使用分布式锁前，必须调用一次 `Store.Ensure(ctx)`，或在迁移中创建 `rise_cache_locks(key VARCHAR(512) PRIMARY KEY, value BYTEA NOT NULL, expires_at TIMESTAMPTZ)`（与 `Ensure` 中的 DDL 完全一致）；锁方法本身不会自动建表。数据库锁逻辑 key 因带 14 字节前缀，最长 498 字节。

### v2.1.1 复审治理（ADR-098）

> 基于 `review-2026-12-25-goals-v2.1.1.md` 的治理整改；公开 API 仅纯增量新增 `config.LoadDotenv(string) (bool, error)`，v2.x 兼容。真实预发冒烟/强隔离 AI 盲测/TP5.1 开发者实测仍为未完成的外部验证项（不宣称已交付）。

#### Added

- **`.env` 运行时显式加载（P1-1）**：`config.LoadDotenv(path)`（OS 环境变量优先不覆盖、`RISEGO_NO_DOTENV=1/true` 关闭、缺失文件合法、非法行 `invalid_argument`）；Starter `bootstrap.New` 启动最早阶段自动加载 `.env`，`rise doctor` 与 `cli config:check` 共用同一解析语义；`cli` 的 `requireDB` 错误提示改为覆盖 DSN/`config/database.yaml` 与 `.env` 加载状态。
- **API surface 符号级分层元数据（P2-3）**：`api-surface.json` 新增并列 `non_default_layers` 保留 `symbol_exceptions` 的 `optional`/`professional` 有效层；`archcheck` 增加完整性守卫。
- **应用运维子命令 `--json`（P2-2）**：`config:check`、`migrate:status`、`queue:failed`、`queue:retry`、`view:check`、`view:list` 统一输出 `{ok,...}` / 错误信封（`code/status/meta/problems`）。
- **发布基线指针与候选预检（P1-3）**：`.release-baseline` 指向最近成功 Release tag（PR 与 tag 统一用于 `apicheck`）；`release.yml` 支持 `workflow_dispatch` 输入版本，完整 CI/security + `version-check --release` + goreleaser snapshot dry-run 通过后才在同一 commit 创建 tag；`release-check.sh` 补齐 `version-check.sh --release`、`golangci-lint run`、`internal/doclinks`、`mkdocs build --strict` 与可选 goreleaser snapshot。
- **ADR-098** 记录上述决策与未完成边界。

#### Changed

- **`skillcheck`（P1-2）**：移除“声明版本必须 ≥ 当前版本”的反向下限，仅拒绝声明版本高于当前开发版本；`-release-tag` 按每个 Skill 声明的最低版本解析对应 `vX.Y.Z` tag 的发布面（缓存 tag→surface，tag 不存在跳过）；签名校验保留完整 `*Type.Method`/`Type.Method` 键；16 个应用 Skills 恢复真实最低适用版本（`risego-orm` 为 `v2.1.0+`，其余 `v2.0.0+`）。
- **`rise ai:sync`（P1-2）**：CLI 版本与项目依赖版本不一致（含 CLI 更高）时拒绝并提示匹配版本；`AGENTS.md` 框架版本写入受管版本块（`<!-- risego:version:start ... -->`），普通同步仅原子替换该区块；`.risego-template` 记录模板类型，`AGENTS.md` 按 `minimal` 与 `api/web/admin` 渲染实际装配能力，`RequirePermissionWithPolicy` 不再列为默认 MUST。
- **`config:check` 与 `doctor --config`（P2-2）**：改为扫描 `config/*.yaml` 实际存在文件（不要求七件套齐全）；Starter 模板传入 `ConfigDir: "config"` 并注册自身 `log`/`database`/`auth`（或 `database`）类型化 Schema。
- **`minimal` + `make:resource`（P2-4）**：未显式传 `--auth` 时前置拒绝并给出 `--auth=none`（本地原型）与 `--template api`/显式 `--auth=required` 两条路径，不再静默生成全 401 路由；文档与 Skills 同步。
- **分层与插件口径（P2-1/P2-3）**：`plugin` 统一为“v2.x 内同样受 SemVer 门禁冻结，`experimental` 仅表示接口设计可能在未来 major 调整”；`core` 层定义澄清为允许被全部模板 import 的核心包集合而非 minimal 默认装配清单；框架 `AGENTS.md` 修正 TP5.1 时间戳列名与旧 1.x 措辞，`release-checklist.md` 对齐 ADR-095/apicheck 与现行发布流程。
- **ORM（P2-4/P3）**：`orm.Builder` GoDoc 与 ORM Skills 增加“原地可变、一次构建一次终结、分支用 `repo.Query(ctx)` 或 `Scope`”提示；`orm/meta.go` 模型定义错误码统一 `invalid_argument`。

#### Fixed

- 修复 `.env` 承诺与运行时不一致导致 Quickstart 第 3 步 `migrate` 失败并误导修改 bootstrap 的问题。
- 修复 `ai:sync` 与 `skillcheck` 版本逻辑自相抵消、`AGENTS.md` 版本随升级永久失真的问题。
- 修复 `api-surface.json` 压平符号层信息、`config:check` 默认空转与 minimal 硬冲突、`cmd/rise` 目录查找错误缺少错误码的问题。

#### 升级说明（复审治理）

- 新增 `config.LoadDotenv` 纯增量；生成项目 `bootstrap` 自动加载 `.env`（生产可用 `RISEGO_NO_DOTENV=1` 显式关闭）。
- 行为收紧：`minimal` 项目中 `rise make:resource`/`make:crud` 未显式传 `--auth` 将返回 `invalid_argument`（请显式 `--auth=none` 仅本地原型，或改用 `--template api`/显式 `--auth=required`）；`rise ai:sync` 在 CLI 与项目依赖版本不一致时拒绝（请安装匹配版本 CLI）。

## [v2.1.1] — 2026-12-25 替代发布：修复 v2.1.0 的 CI 门禁

> `v2.1.0` tag 已推送但远端 Actions 失败（`static analysis`：gosec G703/G602 与未使用函数 `listFilesIn`；`docs`/Release verify：`CHANGELOG.md`、ADR-097 引用了仅存在于生成项目中的 manifest 路径被 doclinks 误判为仓库路径）。按“标签只增不改”政策不移动 `v2.1.0`，由 `v2.1.1` 替代发布；功能、公开 API 与 `v2.1.0` 相同，仅修复门禁与文档引用。

### Fixed

- **CI 静态检查修复**：`internal/apisurface` 路径探测补充 gosec 说明；`internal/scaffold` 版本比较改为有界循环消除 G602；移除 `cmd/rise` 中已无引用的 `listFilesIn`。
- **文档路径引用修复**：CHANGELOG 与 ADR-097 改为说明应用项目 `.agents/skills/` 目录内的 manifest 文件，不再写入框架仓库不存在的完整路径。

## [v2.1.0] — 2026-12-25 治理后复审整改（ADR-095 / ADR-096 / ADR-097）

> 本段为基于 v2.0.4 两次评审（`review-2026-12-25-goals-v2.0.4.md`、`review-2026-12-25-goals-post-governance.md`）的治理整改汇总，全部公开 Go API 变更均为纯增量或文档标记，v2.x SemVer 兼容（相对 `v2.0.4` `x/exp/apidiff` 不兼容项为 0）。

### Added

- **ADR-095 API 兼容门禁与事实源重构**：新增 `internal/compatgate`（BREAKING 放行仅在 `go.mod` 模块路径 `/vN` 主版本真实递增 + 有效非 ADR-092 ADR + 显式 `API_SURFACE_ALLOW_REMOVALS=1` 下成立，v2.x 数学上无法放行）；`internal/apisurface` 升级为 `go/packages`+`go/types` 全深度类型扫描（自动收录 `queue/driver/redisbackend` 等全部公开包，补齐 `name`/`layer`/`status`/`deprecated`/`non_default` 元数据，删除跨包同名假移动豁免）；新增 `internal/apicheck` 用 `golang.org/x/exp/apidiff` 做类型语义兼容比对。`docs/package-layers.json` 的 `surface_exempt` 清零。
- **ADR-096 `(*orm.Repository[T]).WithExecutor(exec database.Executor) *Repository[T]`**：在事务内重绑仓储到 `*database.Tx` 时自动继承原仓储全部 `RepositoryOption`（含 `WithTP51Timestamps`/`WithTimestampColumns`/`WithUUIDPK`/版本列/租户/Hooks/关联声明），无需手工重传选项；事务实例与原实例共享 `Hooks` 容器，构造后通过 `repo.Hooks().BeforeCreate(...)` 运行时注册的钩子同样生效。
- **ADR-097 应用侧 AI 资产与 CLI `--json`**：
  - `rise new` 默认生成面向业务项目的 `AGENTS.md`、`CLAUDE.md` 与 16 个 `.agents/skills/<name>/SKILL.md`（源文件位于 `internal/templates/appskills/`，与框架仓库维护用 `.agents/skills/` 分离；每个「正确 API」`go` 块均为含 `package` 的完整可编译包，经 `doctest -strict` 与 `skillcheck` 双门禁校验）。
  - 新增 `rise ai:sync [--force] [--json]` 与 `internal/scaffold.SyncAIContext`：版本以项目 `go.mod` 的 risego 依赖版本（或 `.risego-version`）为准，CLI 版本低于项目依赖时拒绝同步；默认刷新托管 Skills、仅在缺失时创建 `AGENTS.md`/`CLAUDE.md`（`--force` 覆盖前先写 `.bak` 备份）；用户本地修改过的托管 Skill 依据 `.agents/skills/` 目录内的 `.risego-manifest.json` 默认跳过，`--force` 才覆盖。
  - CLI 新增 `--json` 输出：`rise new --json`（`root` 绝对路径、`files` 仅列本次创建）、全部 `rise make:* --json`（文件快照 diff `created`/`modified`）、`rise doctor --json`（`ok/failed/checks`，失败仍输出 JSON 且 exit 1）、`rise ai:sync --json`；应用内建子命令新增 `route:list --json`（`ok/count/routes`，不改动公开 `RouteInfo` 字段 tag）。出错时输出 `{"ok":false,"error":"..."}`，`*errs.Error` 额外携带 `code`/`status`/`meta`。
  - `rise docs [--topic kw] [--json]` 实用化：定位本地仓库或模块缓存中的 `docs/` 与 `appskills` 真实路径，支持关键字过滤及 `docs/adr` 检索（经 `go mod download -json` 可靠获取缓存目录）。

### Changed

- **CI 安全收口（ADR-095）**：`.github/workflows/ci.yml` API 兼容性门禁不再读取仓库常驻 `vars.API_SURFACE_ALLOW_REMOVALS` / `vars.API_SURFACE_BREAKING_ADR`（仓库 Settings 遗留同名 Variables 建议删除），改用 `git archive` 干净基线 + `apicheck`；仅当 `workflow_dispatch`/`workflow_call` 显式传入 `breaking_adr` 且当前与基线模块路径主版本确实递增时临时放行。废止 ADR-092 §3 常驻变量配置建议。
- **`WithoutRequireQueryLimit` 正式标记 `Deprecated`（ADR-096）**：`database.WithoutRequireQueryLimit`、`(*QueryBuilder).WithoutRequireQueryLimit`、`orm.WithoutRequireQueryLimit` 增加 `Deprecated:` GoDoc 并归类至 `api-surface.json` 的 `deprecated`/`non_default`（名称易被误读为取消限制，实际只恢复 `LIMIT 0` 空集；显式不限行请用 `NoLimit()`），签名与运行时行为不变。
- **关联 Preload 时间戳/软删除列继承（ADR-096）**：父仓储使用 `WithTP51Timestamps`/`WithTimestampColumns`/`WithDeletedAtColumn` 时，未显式指定对应列名的子仓储在 Preload 中自动继承非默认列名（子显式指定的列保持不变；列冲突或无对应字段时回退原映射，不污染共享元数据缓存）。
- **边界与文档纠偏（ADR-096）**：`WithTemplates` GoDoc 与文档去除过时的“1.x 保留/v2.0 清退”字样（保留 Deprecated，v2.x 内兼容）；`Context.Writer()` GoDoc 明确仅限 `http.MaxBytesReader` 等适配包装参数传入、不可直接写响应体（复核确认其内部用途正当，不标 Deprecated）；`plugin` 实验性口径统一为 v2 内经 ADR 调整并在 CHANGELOG 显著提示；`.golangci.yml` depguard `files` 改用 `${base-path}/...` 相对定位（克隆目录改名后分层规则依然生效）并移除不存在的 `v2/router` deny 项；CI 同时执行应用侧 Skills 的 `doctest -strict` 与 `skillcheck`。
- **AI 验收规程补强**：`docs/ai-tasks.md` 与 `docs/ai-task-ledger.md` 新增「隐藏验收契约完备性规则」（输出键名/结构/文案契约必须公开写明），结果归因细分 `契约歧义失败` 与 `框架 API 易用性失败`（不改写历史原始记录）；`docs/release-checklist.md` 增加下一 minor 版本（v2.1.0 起）的真实外部预发验收门槛。
- **迁移文档与示例补强**：`docs/migration/tp51-to-risego.md` 新增 TP `where` 三种写法到 RiseGo 参数化 API 的可编译对照与 `--timestamps=tp51` 醒目提示；`docs/04` 新增 `orm.Optional[T]`（`.Get()`）与 `Builder.Value`（标量 `any`）易混 API 辨析与可编译示例；`docs/ai-context.md` 修正并落实“生成项目自带 AGENTS.md 与 Skills”承诺。

### Fixed

- **`api-surface.json` 的 `non_default` 元数据重构（ADR-095）**：`internal/apisurface` 改为合并 `docs/package-layers.json` 的 `symbol_exceptions` 与 `docs/migration/README.md` §2 表格两源，按包/接收者作用域解析并保留 `*Type.Method` / `Type.Method` 完整方法键，不再按裸符号名全局匹配（修复 `config.Load`/`session.Load` 被误标 `advanced`、`validate.Only` 被误标 `migration`、`queue` 的 `Complete`/`Fail` 裸方法名等；21 条 `symbol_exceptions` 全部生效）；扫描补齐导出接口方法及其 `Deprecated` 标记，跳过仅含 `_test.go` 的测试专用目录；`api-surface.json` 升级为 `schema_version: 2` 顶层对象（`module`/`generated_by`/`packages`；读取端兼容历史裸数组基线），嵌套模块向上查找仓库分层清单补齐 `layer`；新增 `archcheck` 元数据/层级/非空符号守卫与 `apisurface` 单元测试。
- **CI/发布门禁补齐**：`.github/workflows/ci.yml` 的 Doctest 覆盖 `internal/templates/appskills`，`apicheck` 追加 `storage/s3` 独立模块检查，`breaking_adr` 经步骤 `env` 传递不再直接插值进 shell；`scripts/release-check.sh` 同步覆盖 appskills doctest/skillcheck 与根模块 + `storage/s3` 的 `apicheck`；新增应用侧 Skills 守卫测试；`skillcheck` 新增 `-release-tag` 模式（经 `git show <tag>:api-surface.json` 校验声明最低版本对应的发布面是否包含所引符号，CI/release-check 默认启用）；`apicheck` 放行时打印 ADR 标题并提示人工审核；`route:list --json` 错误路径输出统一 JSON 信封。
- **文档与元数据纠偏**：活跃文档/模板残留的“1.x 保留 / v2.0 清退候选”措辞统一更新为“v2.x 内保留兼容，后续 major 评审清退计划”；`docs/ai-context.md` 验证命令同步 appskills doctest、`skillcheck -release-tag` 与根模块/`storage/s3` apicheck；`ai:sync` 对无 manifest 的旧项目首次同步也跳过本地修改过的托管 Skill，`--force` 覆盖前写 `.bak`；`skillcheck -release-tag` 同时校验发布面签名条目存在；测试去掉硬编码版本/ADR 区间（引用 `Version` 与动态最大 ADR）；`docs/architecture-boundaries.md` 补充 `api-surface.json` 字段契约；`docs/release-checklist.md` 标注 ADR-031 为历史政策并补充 `storage/s3` apicheck；`llms.txt` 修正默认时间戳列名表述；`.agents/skills/risego-orm` 补充 `WithExecutor`/Preload 继承说明并将声明适用版本提升至 `v2.1.0+`；`rise doctor` 增加 `go.mod` risego 依赖版本与 CLI/`.risego-version` 一致性检查。

## [v2.0.4] — 2026-12-25 发布门禁修复（替代 v2.0.3 发布）

### Fixed

- **tag/Release 工作流基准门禁误用静态基线（scripts/bench-check.sh）**：`BENCH_BASE_REF` 来自 tag push 的 `github.event.before` 为全零 SHA 时，原脚本仅在 `BASE_REF` 为空时才回退 `HEAD^`，导致 Release 的 CI `verify / quality` 使用跨机器静态基线并在共享 runner 噪声下误报（`BenchmarkMemoryCacheGet` 1003.0ns/op vs 基线 871.9ns/op，+15.03%）。现将不可解析/全零 base 归一为空并回退 `HEAD^` 配对基线；`perf.yml` 检出改为 `fetch-depth: 0` 以支持配对基线。
- **发布说明**：`v2.0.3` tag 已推送且代码门禁除上述基准误报外全部通过，但 Release 工作流失败未产出发布产物。按仓库“标签只增不改”政策不移动 `v2.0.3`，`v2.0.4` 为替代发布；其 Go 代码、公开 API 与行为同 `v2.0.3`，无额外兼容性变更（`api-surface.json` 无 diff）。

### 升级说明（v2.0.3 → v2.0.4）

- 无公开 API 或行为变更；仅修复发布/CI 基准门禁脚本与 perf 工作流检出深度。升级到 `v2.0.4` 后能力与 `v2.0.3` 文档一致，行为收紧项仍见 `## [v2.0.3]` 升级说明与 `docs/migration/v1-to-v2.md` §8。

## [v2.0.3] — 2026-12-25 框架审查整改（分页 URL 校验、行锁事务校验、测试隔离与安全扫描）

> 注：tag `v2.0.3` 已推送但 Release 工作流因基准门禁静态基线噪声误报失败，未产出 Release 产物；由 `v2.0.4` 替代发布。

### Added

- **审查整改 ADR-094**：记录分页 URL 校验、行锁事务校验、测试隔离与安全扫描加固的决策、兼容性与影响边界。

### Changed

- **`paginate.Links` 的 `BaseURL` 仅允许站内本地路径/查询（P1-02/ADR-094）**：带 scheme/host（`javascript:`、`data:`、`http:`、`//host`）、反斜杠、控制字符或编码斜杠混淆为 `//` 开头的值一律忽略，回退为仅输出同源查询参数链接（`?page=N`），保留 `Query` 参数；合法本地路径输出不变。函数签名不变。`examples/blog-api` 分页基址改为固定 `"/"`，不再取 `ctx.Request().URL.Path`。
- **非事务执行行锁查询由静默失效改为显式报错（P2-03/ADR-094）**：`db.Table(...).ForUpdate()/ForShare()` 在 `SQL`/`Build`/`Get`/`First`/`Value`/`Count`（含 ORM 仓储）返回 `invalid_argument`，提示改用 `Transaction` 闭包参数 `tx.Table(...)` / `orm.New[T](tx)`；事务内与纯构建模式行为不变。
- **`internal/doctest` 临时模块迁至系统临时目录（P2-02/ADR-094）**：不再在仓库根创建 `doctest-tmp-*`，通过 `go.mod` `replace` 引用本仓库并复制 `go.sum` 构建文档代码块；`internal/archcheck.skipDir` 增加 `doctest-tmp-*` 历史残留豁免，并更新过时注释。
- **示例认证配置去高熵密钥（P1-01/ADR-094）**：`examples/blog-api/config/auth.yaml` 的 `secret` 改为满足 ≥32 字节校验的低熵本地演示占位，生产必须经 `RISEGO_AUTH_SECRET` 注入真实密钥；`.gitleaks.toml` 仅精确豁免历史提交中出现的两个公开示例占位值。
- **`stress_test.go` 统计口径修正（P3/ADR-094）**：QPS 仅统计 HTTP 200 成功响应；延迟样本改为蓄水池抽样保留全时段分位数，注释与实现一致。

### Fixed

- **`secret-scan` 门禁假绿与周扫滞留失败（P1-01/ADR-094）**：`.github/workflows/security.yml` 改用固定版本 `gitleaks v8.30.1` CLI（下载校验 SHA-256），对所有事件执行 `gitleaks git --config .gitleaks.toml` 全历史扫描，消除 `gitleaks-action` 在 `schedule`/push 下的范围差异。

### 升级说明（v2.0.2 → v2.0.3）

- 无公开 Go API 增删/改名/签名变更，`api-surface.json` 无 diff。
- 行为收紧：调用方传入外部绝对 URL 给 `paginate.Links` 时不再生成绝对链接，而是回退为同源 `?page=N`；请在 `BaseURL` 传本地路由路径（禁止请求 `URL.Path`/Referer/query 等不可信值）。
- 行为收紧：非事务 `db.Table(...)` / `orm.New[T](db)` 上执行 `ForUpdate`/`ForShare` 现返回 `invalid_argument`；请在 `db.Transaction` 闭包内用 `tx.Table(...)` 或 `orm.New[T](tx)`。
- `examples/blog-api/config/auth.yaml` 默认密钥为公开低熵占位，仅本地演示；生产部署必须设置 ≥32 字节的 `RISEGO_AUTH_SECRET`。

## [v2.0.2] — 2026-12-21 ORM 与 PostgreSQL 18 深度专项审计整改

### Added

- **开发手册入站**：新增 `docs/manual/` 开发手册（序言、基础、架构、路由、控制器、请求、响应、数据库、模型、视图、模板、错误与日志、调试、验证、杂项、命令行、扩展库、安全与性能、附录），接入 `mkdocs.yml` 导航与 `extra_css`，并补充 `pymdownx.highlight`/`superfences` 代码高亮扩展。

### Changed

- **深层嵌入字段由静默忽略改为构造期报错**：`orm` 元数据解析在匿名嵌入结构体层级超过两层时返回 `invalid_argument`（由 `orm.New` 在构造期 panic），与 `Patch`/`Mask` 的既有行为一致。此前深层字段会被静默丢弃；依赖该行为的模型需在启动时修正结构（行为变更，无公开 API 签名调整）。

### Fixed

- **无符号整型主键 Save panic（ORM-001/004）**：`Save` 与版本化 `Save` 统一经 `fieldInt64Value` 安全读取主键，uint ≤ MaxInt64 正常写入，超过 MaxInt64 返回 `invalid_argument` 而非 panic；`CursorPaginate` 的整数主键游标编码同步改为安全读取。
- **CreateAll 部分失败丢失影响行数（ORM-002）**：批量插入某批失败时返回此前已成功写入的行数（此前固定返回 0），与 AfterCreate 钩子失败路径的返回值语义一致。
- **批量 ID 去重语义统一（ORM-003）**：`UpdateByIDs`/`DeleteByIDs` 的 Hooks 路径与 raw 路径现均在公共入口去重，避免重复 ID 触发重复的模型事件与重复更新；`DeleteByIDs` 的同类不一致一并修复。

### 升级说明（v2.0.1 → v2.0.2）

- 无公开 Go API 移除或签名变更，import 路径仍为 `github.com/baibanser/risego/v2`；既有 v2.0.1/v2.0.0 项目无需重建模板，`rise doctor` 模板版本检查按同 major/minor 兼容规则通过。
- 行为变更：匿名嵌入结构体层级超过两层的模型此前深层字段被静默忽略，现改为构造期报错；依赖该行为的模型须在启动前展平结构或显式声明字段。
- 无符号整型主键现可在 `uint ≤ MaxInt64` 范围正常 Save；超出 `int64` 范围返回 `invalid_argument`。PostgreSQL `BIGINT` 仍限制在 `int64` 范围内，调用方须自行校验存储边界。

## [v2.0.1] — 生产级质量收尾整改（安全扫描、ADR/文档校准、版本工程）

### Added

- **`paginate.WithWindow(radius int)`（ADR-093）**：自定义 `paginate.Links` 当前页左右页码数量，默认 2，`<=0` 保持默认；增量非 BREAKING，API surface 仅新增该符号。
- **Markdown 链接与仓库路径引用检查**：新增 `internal/doclinks`（Markdown 相对链接/锚点/大小写/URL 编码与正文/行内代码仓库路径存在性检查），接入 CI 文档门禁与 Docs 部署工作流。
- **V2.0.1 验证证据**：`docs/audit/v2.0.1-verification.md` 记录测试、Race、PostgreSQL 18/Redis、CLI、安全与升级验证环境、结果与边界；发布说明见 `docs/audit/v2.0.1-release-notes.md`。

### Changed

- **PostgreSQL 支持范围收窄为 18（v2.0.1 起）**：README、`docs/05`、`docs/release-checklist.md`、`docs/en/quick-start.md`、CI 矩阵统一为 PostgreSQL 18；`rise doctor` 数据库版本检查最低支持版本由 16 提升为 18（16 不再属于支持矩阵，无数据库的 doctor 检查不受影响）。
- **模板版本兼容策略（`.risego-version`）**：`rise doctor` 对项目模板版本与 CLI 版本采用同 major/minor 兼容——同 major/minor 内项目 patch ≤ CLI patch 通过；项目 patch 更新或跨 major/minor 时失败并提示升级 CLI 或运行 `rise new` 重新对齐。v2.0.0 生成的项目升级到 v2.0.1 CLI 不会因模板版本检查失败。
- **ADR 状态规范与发布事实校准（ADR-074/077/092）**：移除 ADR-074/077 决策正文“规划中/未实现”等过期表述，明确已实现与未实现边界；ADR-092 与索引记录 v2.0.0 Tag、GitHub Release 与工作流成功事实（GitHub API 2026-12-21 查证）；`docs/adr/README.md` 增加状态/编写规范并兼容既有中文字段，不批量改写历史 ADR。
- **仓库外历史材料引用标注**：仓库内原本指向仓库外 V2 历史材料的路径引用已统一改为“仓库外工作区历史材料（未随仓库版本化）”，迁移指南以 `docs/migration/` 为准。

### Fixed

- **doctor 安全扫描 fail-open（RG201-P1-001）**：`checkAuthNoneRoutes()` 不再吞掉文件遍历与读取错误，返回含路径/底层原因的错误；`checkSecurity()` 不再忽略 `.env` 读取错误；忽略目录规则集中并测试；新增可注入测试 seam 覆盖遍历/读取/`.env` 读取失败与 CLI 失败路径。
- **V2.0 审查整改（ADR-093）**：F-01 `--timestamps=tp51` + `belongs` 生成器将目标生成仓储的 tp51 选项传播到关系子仓储与生成集成测试（并新增真实 PG 集成测试）；F-02 模板 parser 接受 TP5.1 可选 `{/case}` 闭合标签；F-03 修正迁移指南 `validate` 示例并增加文档守卫；F-04 `Where` 参数名不存在于路由 pattern 时注册期 panic（普通路由与 `Resource`）；F-05 `paginate.Links` 默认页码窗口 ±2 并首尾页/省略号折叠；F-06 `belongs` 目标模型缺失时生成器预检返回 `invalid_argument` 且不落盘；F-07 `make:module` 对 rise 生成模块骨架幂等跳过/补齐、用户手写文件仍 conflict；F-08 更新 ADR-092 发布状态与仓库 tag/索引一致。

### 升级说明（v2.0.0 → v2.0.1）

- 无公开 Go API 移除或签名变更（`paginate.WithWindow` 为增量 API）；既有 v2.0.0 项目无需重建模板，升级 CLI 至 v2.0.1 后 `rise doctor` 模板版本检查兼容通过。
- 若仍依赖 PostgreSQL 16：v2.0.1 起支持范围收窄为 PostgreSQL 18，`rise doctor` 对低于 18 的服务端版本报错；请升级数据库至 PostgreSQL 18 或继续使用 v2.0.0。
- 详见 `docs/audit/v2.0.1-release-notes.md` 与 `docs/migration/v1-to-v2.md`；AI 盲测/外部采用证据边界不变（外部采用仍为 0 条，AI 隔离仍为工作区裁剪+提示词级非强隔离）。

## [v2.0.0] — V2.0 主版本：TP5.1 体验对齐、模块路径 /v2 与 17 项签名兼容裁决

### Added

- **AI 任务集 2.0（T06–T15）与台账回归规程（ADR-091，RG20-052/053）**：`scripts/ai-tasks/manifest.tsv` 扩展为 15 任务并更新 runner 静态守卫；新增 T06–T15 任务文档与夹具（seed/隐藏验收/参考解），覆盖 CRUD/分页/TP 验证/路由选项与 PATCH/模板 L2/迁移/补测试/PG18 ORM/模块边界/文档修复；`selfcheck --static`/真实 PG `--all` 夹具校准通过（非正式结果）；台账新增失败归因、受影响任务复跑映射、夹具变更记录与按任务类型统计口径，新增 `docs/ai-task-runs/README.md`；受控盲测首轮 T06–T15 × 2 模型 15/20=75%（未达 ≥90% 目标），失败回归 5/5 不计首轮；后续 r3 受控盲测（精简 TASK.md/`go doc` 提示/`max_turns=30`）首次通过 19/20=95% 达 ≥90% 目标（唯一失败 T15 Kimi 已归因；隔离为工作区裁剪+提示词级，非独立容器/OS 账户强隔离，强隔离完整复跑仍未执行；不伪造通过率）。
- **文档信息架构与迁移指南（ADR-090，RG20-055/060/061）**：新增 `docs/migration/tp51-to-risego.md`、`docs/migration/v1-to-v2.md`（含 doctest 编译的 Go 示例；仓库内以 `docs/migration/` 为准，仓库外工作区旧副本未随仓库版本化，不再保证同步）、`docs/migration/README.md`（迁移/弃用/逃生口集中表）、`docs/guides/README.md`（按任务指南）、`docs/reference/README.md`（参考与教程分离）；`mkdocs.yml` 导航按“快速开始/按任务指南/迁移与弃用/AI 开发任务/参考手册”重整；新增 `internal/examplecheck` 示例矩阵与禁用 API 门禁，CI 增加示例编译单测步骤，`examples/blog-api` 改用声明式 `Preload("Comments")` 与 `UpdateFields` 投影更新。
- **AI 项目上下文入口与 Skills 门禁（ADR-089，RG20-050/051）**：新增 `docs/ai-context.md`（权威/证据优先级、使用与贡献路径、首次阅读清单、稳定 API/推荐/禁止/验证命令、16 Skills 清单与子目录规则地图），从 `AGENTS.md`/`CLAUDE.md`/`README.md`/`llms.txt`/`docs/index.md`/`docs/ai-tasks.md`/`mkdocs.yml` 链接；新增子目录规则 `.agents/skills/AGENTS.md`、`internal/templates/AGENTS.md`；`skillcheck` 新增必需章节与代码围栏校验（说明用 ` ```text `，可执行 ` ```go ` 必须为含 `package` 的完整可编译块），`risego-project` 提供首个可编译 Skill 示例（doctest 10 块），并新增仓库 16 Skills 与文档入口守卫测试。
- **PostgreSQL 数组映射与 PG18 验证（ADR-088，RG20-032/034）**：`database.Scan`/`QueryAs` 与 ORM 支持 PostgreSQL 数组（`TEXT[]`/`INTEGER[]` 等经 pgx 返回 `[]any`）映射到 Go 切片（如 `[]string`/`[]int32`/`[]int64`），逐元素转换并检查类型/溢出；任一元素失败整体报错且不部分写入；`[]byte` 行为不变。新增真实 PostgreSQL 集成测试：四类关系查询预算/N+1/投影与 `Load*` 降级（`orm/relation_budget_integration_test.go`）、UUID/JSONB/数组/enum/`NUMERIC(38,18)`/DATE/TIMESTAMPTZ/NULL 往返（`database/pg18_types_integration_test.go`、`orm/pg_types_pg18_integration_test.go`）、小连接池并发/保存点/回滚/取消/错误映射（`database/pg18_tx_integration_test.go`）。
- **分层依赖闭包守卫与默认配置收敛（ADR-087，RG20-010/011）**：`internal/archcheck` 模板 core-only 扫描覆盖全部 `.go.tmpl`，新增按模板叠层合并的传递闭包守卫（Starter 闭包零 optional/professional，`minimal` 不直接依赖 `tenant`/专业能力）；`internal/scaffold/template_files_test.go` 覆盖 minimal 配置唯一、最小 `.env.example`、四模板配置 YAML 可解析、`config.Load` 名称与生成配置一致、`database.yaml` 默认零值加载与 env 覆盖。
- **查询范围兼容逃生口（ADR-086，RG20-031）**：`database.WithoutRequireQueryLimit()`、`(*database.QueryBuilder).WithoutRequireQueryLimit()`、`orm.WithoutRequireQueryLimit[T]()`；仅恢复 1.x 行为——顶层读查询未声明 `Limit/Page/NoLimit` 时渲染 `LIMIT 0` 安全空集，**不是**无限读取（显式无限读取仍为 `NoLimit()`）；嵌入子查询/CTE/UNION 分支不放宽。

### Changed

- **关系加载查询预算契约（ADR-088，RG20-032）**：`WithHasMany`+`WithHasOne`+`WithManyToMany` 显式 `Preload` 固定为 5 条查询（父 1 + HasMany 1 + HasOne 1 + ManyToMany 中间表/子表各 1），`WithBelongsTo` 为 2 条，不随父行数增长；`Field`+关系仅 `Preload` 保持 `invalid_argument`；`Load*` 保持批量降级路径 1 条查询。
- **minimal Starter 配置收敛（RG20-011/ADR-087）**：`rise new` 默认 `minimal` 仅生成并读取 `config/database.yaml` 与最小 `.env.example`（`RISEGO_APP_ADDR` 可选、`RISEGO_DATABASE_DSN` 启用数据库/`/readyz`/迁移、连接池 env 可选），不再生成未读取的 `config/{app,auth,cache,log,queue,session}.yaml` 与生产设施 env 变量；`api`/`web`/`admin` 保持完整七件套配置模板。仅影响新生成项目，已有项目不自动改写；无公开 Go API 变更。
- **BREAKING：查询范围默认严格（ADR-058/064/086，RG20-031）**：`database`（`NewQueryBuilder`/DB/Tx/Compound）与 `orm.Repository.Query` 默认严格——顶层读查询未声明 `Limit`/`Page`/`NoLimit` 在构建期返回 `invalid_argument` 且不执行 SQL，不再默认渲染 `LIMIT 0`。`First`/`Value`/`Count`/`Paginate`/`CursorPaginate`/`Chunk`、ORM 关联预载与显式 `NoLimit()` 放行；`Limit(0)`/非法分页/负数参数继续报错；写操作语义不变。Starter 模板直接使用默认严格，不再显式传 `WithRequireQueryLimit()`。
- `database.WithRequireQueryLimit()`、`(*database.QueryBuilder).RequireQueryLimit()`、`orm.WithRequireQueryLimit[T]()` 语义调整为“显式要求严格（默认行为）”，用于覆盖逃生口，签名不变。

### Fixed

- **`WithTxGuard` 检测优先级**（ADR-088，RG20-034）：`QueryBuilder` 读/写终结方法在 SQL 构建与严格范围校验前执行事务误用检测；修复默认严格范围（ADR-086）下事务闭包内误用 `db` 被 `invalid_argument` 抢先返回、未按文档 panic 的问题。

### 升级说明（v1.x → V2.0）

- **BREAKING：模块路径与导入**（ADR-092）：module path 升为 `github.com/baibanser/risego/v2`；外部项目更新 `go.mod` 与全部 import 为 `/v2/...`，CLI 改为 `go install github.com/baibanser/risego/v2/cmd/rise@v2.0.0`；相对 v1.8.2 有 17 项签名变更（`cli.Options.Commands`、`Router/Group` 路由方法增加 `...RouteOption`、`Router.Resource`、`RouteInfo` 新字段），放行 ADR 为 `ADR-092`，迁移细节见 `docs/migration/v1-to-v2.md`。
- 检查所有 `*.Query(ctx)...Get(ctx)` / `db.Table(...).Get(ctx)` / `QueryBuilder.Build()` 调用，显式声明读取范围：单条用 `First`/`Find`/`Value`，分页用 `Page`/`Paginate`，确认需要全量时显式 `NoLimit()`。
- 过渡期可对旧代码显式使用 `database.WithoutRequireQueryLimit()` / `(*QueryBuilder).WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 恢复 `LIMIT 0` 安全空集；不要将逃生口当作无限查询开关。嵌入子查询/CTE/UNION 分支始终需要显式范围。
- 详见 `docs/04-数据库与ORM设计规范.md` §0.1/§4.2、`docs/adr/ADR-086-*` 与 `docs/adr/ADR-058/064`。

## [v1.8.2] — 示例配置文档完善（blog-api config 全量注释）

### Added

- `examples/blog-api/config/*.yaml` 全量配置项与中文注释：app/auth/database/view 的 YAML 字段、默认值、环境变量覆盖名与优先级；cache/queue 明确当前固定装配及未接入的调优参考项。
- `examples/blog-api/bootstrap`：DatabaseConfig 支持 `max_conns`/`min_conns`/`conn_max_lifetime`/`connect_retries`/`connect_retry_backoff`，AuthConfig 支持 `audience`（默认 blog-api）。
- `examples/blog-api/bootstrap/config_test.go` 严格加载并断言示例配置全字段/默认值。

### Changed

- `examples/blog-api/README.md` 配置目录说明同步为全量注释模板；示例配置按实际 bootstrap 装配真实可读，未接入项在注释中明确标注“修改不生效”。

### 升级说明（v1.8.2）

- 无公开 Go API 变更；`api-surface.json` 无 diff。示例默认 DSN/监听地址/密钥演示值/audience 与原先行为一致；新增可选项均有默认值。
- `v1.8.0`、`v1.8.1` 历史标签保持不移动。

## [v1.8.1] — 替代发布：v1.8.0 + DAST 基线模板修复

> 本版本替代 v1.8.0（v1.8.0 标签因 Release/Security 工作流 DAST 基线检查失败保留不移动）。内容包含 v1.8.0 全部变更与下述修复。

### Fixed

- `scripts/dast-baseline.sh` 生成 Starter 时显式使用 `--template api`：v1.8.0 默认模板已为 `minimal`（仅核心层，不含 `/metrics` 与 CSRF 中间件），脚本原按旧默认 `api` 断言导致无令牌 `/metrics` 返回 404 而非 401。

### 升级说明（v1.8.1）

- 与 v1.8.0 相同；无公开 API/运行时代码变更（仅发布脚本与版本/文档同步）。`v1.8.0` 标签保留不移动，请使用 `v1.8.1` 及后续版本。

## [v1.8.0] — v1.8 治理发布（ADR-062–072）

### Added

- 三层包边界与默认路径：`docs/package-layers.json`、`docs/architecture-boundaries.md`、默认路径单一入口、新增抽象准入清单、depguard/archcheck 分层门禁（ADR-063–066）。
- `rise new` 默认 `minimal` 核心层模板；`api`/`web`/`admin` 进阶层保留；多模块配置 `config/<module>.yaml` 与 `bootstrap/module_boundary_test.go` 边界守卫；`examples/multi-module` ORM+PostgreSQL 后端（ADR-067–068）。
- CRUD 生成器补齐：PATCH 三态 `Optional`/`:nullable` 校验、PUT/PATCH 事务原子、BelongsTo 显式 Preload、响应 DTO 排除凭据列、无 DB controller/routes 测试（ADR-069）。
- CRUD 生成器 `--uuid` UUID 主键（`orm.UUIDModel`+`WithUUIDPK`+`ParamUUID`+`gen_random_uuid()`）；Starter 生成 `database/migrations/migrations.go` 并注入 `cli.Options.Migrations`；生成项目 Service 集成测试与 e2e 真实迁移/行为覆盖（ADR-071）。
- AI 友好闭环：`examples/README.md` 示例矩阵、`examples/blog-api` 用户完整 CRUD/缓存详情/关联 include、`docs/ai-tasks.md` + T01–T05 夹具、`scripts/ai-task-run.sh`、`docs/ai-task-ledger.md` 首轮 5 条开卷真实记录（ADR-071 及治理批次）。
- 生命周期联动：真实 PostgreSQL/Redis/Queue/Scheduler App 阶段顺序与资源关闭集成测试、进程内停机超时标准；`examples/snippets` 可编译示例。

### Changed

- `WithTemplates` 标为 Deprecated（1.x 保留、新代码用 `WithViewConfig`，v2.0 清退候选）；文档示例按“可编译 examples/snippets / `text` 示意片段”分类；skillcheck 增加签名条目校验（ADR-072）。
- `docs/05`、release-checklist、coverage、Skills/AGENTS/llms 与 CI/release-check 的 v1.8 版本、示例与自检门禁同步；CI 接入 `selfcheck --static` 与 PostgreSQL 16 矩阵 `selfcheck --all`。
- `api-surface.json` 仅清理 35 个未导出接收者方法条目（ADR-062），公开导出 API 0 移除/0 改名/0 签名变更。

### Fixed

- 修复数据库唯一冲突/死锁错误包装丢失 409 状态；修复 CRUD PATCH 校验错误默认 500。
- 生成项目 `migrate` 清单接线与 UUID 迁移默认值（`b.Raw ... gen_random_uuid()`）可执行；修复生成项目缺少迁移注入的问题。
- 修复 T04 隐藏验收夹具辅助类型命名冲突（验收器改用 acceptance 前缀）。

### 升级说明（v1.8.0）

- 兼容性：公开导出 API 保持兼容（surface 仅移除未导出接收者噪声条目）；新增 `--uuid` CLI 能力为显式 opt-in，默认仍 int64。
- 依赖与安全：继续 PostgreSQL 单库/PostgreSQL 16/18 + Redis 7 CI 矩阵；`WithTemplates` 已标 Deprecated。
- AI/示例：首轮记录为开卷并行批次，仅证明流程与夹具可区分坏解/参考解，不代表通用通过率或效率结论；真实采用台账仍为 0 条。
- 已知边界：`:nullable` 响应仍为值类型（NULL 读回零值，可空 DTO 后续独立决策）；UUID 目标 BelongsTo 仓储选项手工配置。

## [v1.7.24] — 多模块与 ORM 开发体验专项整改（阶段一至三，ADR-058～061）

### Added

- **`rise make:module <module>` 标准模块骨架**：校验模块标识符（拒绝 `common`/路径穿越/非法参数），创建 `app/<module>/{controller,service,model,validate,routes}/.gitkeep`、`routes/doc.go`、`routes_test.go` 与模块 `README.md`；不修改 bootstrap/根路由、不覆盖用户文件，已有占位目录幂等跳过。
- **CRUD PUT/PATCH 全链路**：`make:crud` 生成 PUT 完整更新与 PATCH 三态更新（`Patch<Name>Request`/`Validate()`/`Patch<Name>Input`/Controller/Service/PATCH 路由）；`--field` 支持 `:nullable`、`:updatable`/`:no-update`，凭证/金额/状态/归属等敏感列默认不进入更新。
- **ORM 严格读范围模式（ADR-058）**：新增 `database.WithRequireQueryLimit()`、`(*database.QueryBuilder).RequireQueryLimit()`、`orm.WithRequireQueryLimit[T]()`；开启后未声明 `Limit`/`Page`/`NoLimit` 的顶层读查询构建期返回 `invalid_argument`，默认仍保持 `LIMIT 0` 兼容契约。
- **租户关联隔离（ADR-059）**：新增 `orm.WithTenantExempt`、`orm.WithTenantManyToMany`、`orm.WithGlobalManyToMany`；父仓储启用租户时关系子仓储必须启用租户列或显式全局例外，ManyToMany 必须声明中间表租户列或显式全局关联表。
- **PATCH 三态反序列化（ADR-060）**：`orm.Optional[T]` 新增 `UnmarshalJSON` / `UnmarshalText`，支持缺键=None、显式 `null`=Null、提交值=Some 的 JSON/表单绑定；生成 PATCH 校验对 `Some` 字段投影执行原更新校验规则。
- **文档与示例（ADR-061）**：新增 `examples/multi-module` 多模块示例（catalog/orders 经接口 + bootstrap 注入协作，含 HTTP 冒烟与 import 边界测试）；`docs/04` 更新选型/租户示例与 `docs/observability` N+1 示例升级为 strict doctest 可编译 Go 包；新增模块依赖规范与文档一致性关键词守卫。

### Changed

- **生成器路由与目录安全**：`make:crud` 路由改生成到 `app/<moduleDir>/routes/<table>.go`（`package routes`，`Register<Name>Routes(g, ctrl, auth)` 显式注入认证包装），不再写入根 `routes/`；`make:crud` 与单项 `make:model/service/controller/validate` 的 `--dir` 统一校验并实际生效；生成器先全量冲突预检再独占创建，失败回滚且不遗留半套文件。
- **查询范围状态契约**：`Limit`/`Page`/`NoLimit` 混用统一为后调用者覆盖并清理互斥状态，`CompoundQuery` 同步对齐；`Limit(n <= 0)` 继续返回 `invalid_argument`。

### Fixed

- 修复 `make:model/service/controller/validate` 忽略 `--dir` 导致落盘位置与 import 不一致的问题；修复生成器冲突时可能留下部分文件、迁移目标覆盖已有文件的问题。
- 修复父仓储启用租户而子仓储未启用租户时关联加载静默未隔离的问题；ManyToMany 中间表查询支持租户列过滤并保证缺租户在任何 SQL 前失败关闭。

### 升级说明（v1.7.24）

- 公开 API 仅新增 8 个导出符号（`database.WithRequireQueryLimit`、`(*database.QueryBuilder).RequireQueryLimit`、`orm.WithRequireQueryLimit`、`orm.WithTenantExempt`、`orm.WithTenantManyToMany`、`orm.WithGlobalManyToMany`、`(*orm.Optional[T]).UnmarshalJSON`、`(*orm.Optional[T]).UnmarshalText`），0 移除、0 签名变更。
- 路由生成路径/函数签名变化：新生成资源路由位于模块内 `app/<module>/routes/`，旧项目根 `routes/*.go` 不自动移动；升级模板后按模块路由与显式认证包装重新接线。
- 生成器更新策略变化：敏感列默认不再进入 PUT/PATCH 更新，需显式 `:updatable` 才开放；PATCH 显式 `null` 仅对 `:nullable` 字段允许，未声明的非可空字段返回 `invalid_argument`；`PUT` 仍为零值完整替换。当前生成模型为值类型，SQL NULL 读回按 ORM 映射为零值。
- 租户行为收紧：父仓储启用租户时，关系子仓储未启用租户且未声明 `WithTenantExempt`、或 ManyToMany 未声明 `WithTenantManyToMany`/`WithGlobalManyToMany`，将在构造期 panic（`invalid_argument`）；需按错误提示补齐配置；未启用租户的模型/关系行为不变。
- 查询默认 `LIMIT 0` 未切换为报错；需要强约束请开启严格范围模式。`Limit`/`Page`/`NoLimit` 混用的查询按后调用者覆盖复核结果。
- 文档示例 `docs/04`、`docs/observability` 新增可编译示例与关键词守卫；`api-surface.json` 已刷新。

## [v1.7.23] — 替代发布：v1.7.22 第二轮复审整改与 CRUD 生成器增强（CI 服务镜像源修复）

> 本版本替代 v1.7.22（v1.7.22 标签因 CI 启动 postgres service 容器时拉取 `public.ecr.aws/docker/library/postgres:16-alpine` 返回 `Data limit exceeded` 未完成 Release；标签保留不移动）。内容包含 v1.7.22 全部变更与 CI 修复。

### Fixed

- **CI 服务容器镜像源**：`quality` 与 `integration` 的 PostgreSQL 16/18-alpine 与 Redis 7-alpine service 统一从 `public.ecr.aws/docker/library/*` 切换为 `mirror.gcr.io/library/*`（Docker 官方镜像镜像），避开 ECR Public 数据配额限制与 Docker Hub 直接鉴权/限流；已本地验证三个 tag manifest 均可匿名访问。

### 升级说明（v1.7.23）

- 与 v1.7.22 相同（见下方 `[v1.7.22]` 段落）；本补丁仅修复 CI 服务容器镜像源，无运行时代码/API/测试行为变化；`api-surface.json` 相对 v1.7.19 仍为新增 8 个导出符号、0 移除/0 签名变更。

## [v1.7.22] — 替代发布：v1.7.21 第二轮复审整改与 CRUD 生成器增强（短测稳定性与覆盖率门禁修复）

> 本版本替代 v1.7.21（v1.7.21 标签因 quality `go test ./... -short` 中查询超时测试偶发失败与分项覆盖率棘轮（crypt/orm/migrate/idempotency 低于基线）未完成 Release；标签保留不移动）。内容包含 v1.7.21 全部变更与修复。

### Fixed

- **短测稳定性（`database`）**：`TestWithQueryTimeoutExplicitOnly` 的短超时伪实现改为在派生 ctx 有短 deadline 时直接等待 `ctx.Done()`，避免 5ms 超时定时器与 30ms 成功分支在调度延迟下同时就绪导致 `select` 随机命中成功分支。
- **分项覆盖率棘轮**：补充未覆盖分支用例，恢复各包不低于基线（`crypt` PHC 畸形段解析/时间参数边界、`orm` 驱动整数转换矩阵、`migrate` 关闭连接池错误分支、`idempotency` 索引名派生/长名称截断/空表名/nil ctx）。

### 升级说明（v1.7.22）

- 与 v1.7.21 相同（见下方 `[v1.7.21]` 段落）；本补丁仅修复测试稳定性与覆盖率门禁，无运行时代码/API 行为变化；`api-surface.json` 相对 v1.7.19 仍为新增 8 个导出符号、0 移除/0 签名变更。

## [v1.7.21] — 替代发布：v1.7.20 第二轮复审整改与 CRUD 生成器增强（CI lint/mkdocs/测试稳定性修复）

> 本版本替代 v1.7.20（v1.7.20 标签因 CI `golangci-lint` staticcheck SA1019、`mkdocs build --strict` 链接解析告警与 OIDC 回调测试签名篡改样本偶发失败未完成 Release；标签保留不移动）。内容包含 v1.7.20 全部变更与 CI 修复。

### Fixed

- **golangci-lint（staticcheck SA1019）**：`queue/otel_internal_test.go` 改用 `go.opentelemetry.io/otel/trace/noop.NewTracerProvider()`，移除已弃用的 `trace.NewNoopTracerProvider`。
- **mkdocs 严格构建**：`docs/04` §5.10 修正 `belongs=Struct` 条目中的嵌套反引号，消除 MkDocs 将行内代码误解析为文档链接的告警。
- **OIDC 测试稳定性**：`auth/oidc` 的 `TestCallbackRejections` 签名篡改用例改为翻转签名段中间字符，避免原 token 末尾恰为 `AA` 时测试样本与原文相同导致偶发失败。

### 升级说明（v1.7.21）

- 与 v1.7.20 相同（见下方 `[v1.7.20]` 段落）；本补丁仅修复 CI 门禁与测试稳定性，无运行时代码/API 行为变化；`api-surface.json` 相对 v1.7.19 仍为新增 8 个导出符号、0 移除/0 签名变更。

## [v1.7.20] — 第二轮复审整改与 CRUD 生成器增强（ADR-053–057）

> 在 v1.7.19 基础上完成第一轮复核整改（B/P，ADR-053/054）与第二轮复审整改（N-01~N-08，ADR-055/056/057）。1.x 兼容：`api-surface.json` 相对 v1.7.19 新增 8 个导出符号、0 移除/0 签名变更；采用与验证台账仍为 0 条（`docs/adopters.md`，不将目标表述为已达成）。

### 复核整改（B-01~B-09、P-01/P-04/P-05）

- **Fixed — 行锁与分页 SQL（B-01）**：`QueryBuilder.limitOne` 与 `orm.CursorPaginate` 改由渲染器统一输出 `LIMIT` 于 `FOR UPDATE/FOR SHARE` 之前，修复行锁 + `First/Value/CursorPaginate` 的 PostgreSQL 语法错误。
- **Fixed — Count 高级子句（B-05）**：`Distinct/DistinctOn/GroupBy/Having` 查询的 `Count` 改用外层 `count(*)` 包裹子查询，`orm.Paginate` 的 `Total` 与结果集一致；普通查询 SQL 形态不变。
- **Fixed — 游标分页选列校验（B-08）**：`Field` 显式选列缺少主键列（UUID 模型还需 `created_at`）时 `CursorPaginate` 返回 `invalid_argument`，不再静默反复返回第一页。
- **Fixed — view nil 嵌入指针（B-09）**：`structField` 使用 `FieldByIndexErr` 安全取值，模板访问 nil 嵌入结构体提升字段不再 panic。
- **Fixed — Accept-Encoding q 值（B-02）**：压缩中间件按数值解析 `q` 参数（大小写不敏感、参数顺序无关），`gzip;q=0.5` 等正值编码不再被误判为拒绝。
- **Fixed — session 超长 Max-Age（B-03）**：`SetCookieHeader` 改用 `strconv.FormatInt`，修复超长 `AbsoluteTimeout` 触发定宽 `itoa` 越界 panic。
- **Fixed — 上传生命周期（B-04）**：`UploadedFile.Save` 复制前 `Seek(0)` 支持重复保存并返回绝对路径；请求结束时关闭 `Context.File` 打开的文件句柄后再清理临时文件；`internal/upload.Save` 检查 `Close` 错误。
- **Fixed — cron `*/n` 日/周语义（B-06）**：star 字段分支对日/周实际解析限制取 AND（对齐 Vixie/cronie），修复 `*/2` 等表达式丢弃字段限制的问题。
- **Fixed — schedule 优雅排空（B-07）**：任务执行 ctx 与停机信号解耦，停机后在宽限期内等待在跑任务完成，超时才取消；锁续期改用 `WithoutCancel` + 短超时。
- **Fixed — 热路径分配（P-01/P-04/P-05）**：非 recording DB span 跳过属性构造；`observeDB` 的 `sqlOp` 只计算一次；Hooks/Event 注册改 copy-on-write 实现零拷贝快照；`Context.Logger()` 惰性装配 `request_id/trace_id`，`SetTraceID` 使缓存失效。
- **Added — schedule 停机宽限期选项（B-07）**：新增 `(*schedule.Runner).WithShutdownTimeout(d time.Duration) *Runner`（默认 30s，与 `queue.Worker` 对齐；`d<=0` 启动校验返回 `invalid_argument`）。`api-surface.json` 相对 v1.7.19 为纯新增 1 个方法，无移除/签名变更；ADR 见 [ADR-053](docs/adr/ADR-053-v1.7.19复核整改-第一批P1修复与调度优雅排空.md)。

### 复核整改（B-10~B-28、P-02/P-03/P-06~P-15）

- **Fixed — 查询与 ORM 边界（B-10/B-11/B-12/B-15/B-16/B-21/B-25/B-26）**：`Value()` 保留普通排序（DISTINCT 例外）；`First`/`Paginate` 克隆 Builder 不污染原对象；`context.Canceled` 统一包装为 `client_closed` `*errs.Error`；`Insert/InsertGetID` 空数据返回 `invalid_argument`；`InsertAll` 返回真实受影响行数；`UpdateByIDs/DeleteByIDs` raw 路径去重分块（5000/参数预算），Create/Save 复用单一时间戳；nil `*Optional[T]` 返回 `invalid_argument`。
- **Fixed — 生命周期与错误映射（B-13/B-17/B-18/B-19/B-20/B-22/B-24）**：队列错误映射对齐 database，Worker complete/fail 5s 独立超时；Download/Static 直写状态同步到 Response.Status，SSE 先校验 Flusher；Session 保存用 `WithoutCancel`+5s；JSON `null` body 只解析一次；audit 新增 `WithApp` 构造期关闭绑定；`WithHealthChecks` 拷贝 map；Remember 完成后主动取消计算 ctx。
- **Fixed — 调度/存储/认证边界（B-23/B-27/B-28/B-14）**：`storage/local` 逃逸判定结构化；migrate unlock 失败丢弃连接；queue/schedule `RunOnce` 立即执行首轮；`parseDateClaim` 字符串秒严格 `ParseInt`；Argon2 下界（m≥1024KiB）与非法哈希 dummy 耗时对齐；B-14 经复核**维持**“仅 ScopeWhere 写操作仍 panic”的冻结契约（不采纳放开建议）。
- **Perf/治理（P-02/P-03/P-06~P-15）**：ORM 行映射低风险快路径（基准约 1.45–1.61µs/op、allocs 4→3、3104B/op）；`planFor` 有界哈希缓存；404/405 路由预编译匹配与 405 链复用；`quoteCache` 16 分片；限流内联哈希+LRU O(1) 淘汰；内存缓存到期堆与可选 `WithMaxEntries`；PG `RetryFailed` 单 CTE、Redis Claim 合并 Lua、新增可选 `queue.BatchClaimer` 批量认领；cron 槽位窗口缓存；幂等表 `updated_at` 索引；关联加载父键索引预计算；OnCommit 可选溢出上限 `WithOnCommitOverflowLimit`；view DevReload 内部 200ms 节流与 Globals 预分配。
- **Added**：`audit.WithApp`、`queue.BatchClaimer`（含 PG/Redis `ClaimBatch`）、`cache/memory.NewWithOptions`/`WithMaxEntries`/`Option`、`database.WithOnCommitOverflowLimit`；`api-surface.json` 相对 v1.7.19 仅新增符号、无移除/签名变更；ADR 见 [ADR-054](docs/adr/ADR-054-v1.7.19复核整改-第二批P2与第三批性能治理.md)。

### 复审整改（N-01~N-07）

- **Fixed — Schema 索引默认命名（N-01）**：默认索引名取表基名（忽略 `schema.` 限定），超过 PostgreSQL 63 字节时截断并追加 `_<8位hex>` SHA-256 后缀；显式 `.Name()` 不变。
- **Fixed — ScopeWhere 写入守卫（N-02）**：`QueryBuilder.Insert`/`InsertGetID`/`InsertAll` 携带 `ScopeWhere` 返回 `invalid_argument` 且不执行 SQL；`Upsert` 的 `ScopeWhere` 列必须同时进入 `data` 与 `conflictCols` 且值匹配，否则返回 `invalid_argument`（满足时冲突键纳入作用域列），不再静默忽略；带 WHERE 的 Update/Delete/Increment 空条件 panic 契约不变。
- **Fixed — 空条件分组（N-05）**：`WhereGroup`/`WhereOrGroup` 回调未添加任何条件时返回 `invalid_argument`，不再静默忽略。
- **Changed — 默认错误日志级别（N-06）**：`DefaultErrorHandler` 的 4xx 错误日志级别由 `Warn` 调整为 `Info`（5xx 保持 `Error` + cause，`client_closed` 保持 `Info`）；同步更新 `docs/06` §9 与 `docs/observability.md`，采集/告警规则需同步调整；`AccessLog` 的 4xx `Warn` 约定不变。
- **Performance — Queue OTel 快路径（N-04）**：`queue` 的 OTel span 在非 recording（noop/未采样）时跳过属性切片构造与属性/错误状态写入，与 DB span 快路径一致。
- **Docs — ORM 写路径决策矩阵与报告引用（N-07/N-03）**：`docs/04` §5.9 增加写路径选择矩阵与推荐顺序；ADR/CHANGELOG 中不再使用仓库内不存在的 `docs/review-*.md` 相对路径，改为工作区评审报告说明。
- 无导出 API 变更，`api-surface.json` 不变；ADR 见 [ADR-055](docs/adr/ADR-055-v1.7.19复审整改-索引命名与作用域写入守卫-空分组-日志级别与写路径矩阵.md)。

### 复审整改续（N-08 工程部分）

- **Added — make:crud 字段类型扩展**：`--field` 支持 `decimal/uuid/time/jsonb`（decimal 可写 `name:decimal[:precision[:scale]]`，默认 20,2；uuid 校验 `required,uuid`；time 用 `time.Time`；jsonb 用 `map[string]any`）；模板按需引入 `decimal`/`time` import；`validate` 新增 `uuid` 规则可读消息。
- **Changed — 生成器软删除唯一约束**：`make:crud` 的 `:unique` 由列级 `UNIQUE` 改为 `t.UniqueIndex(col).Where("deleted_at IS NULL")` 部分唯一索引，软删除后可复用唯一值；已有项目需重新生成 CRUD/迁移或手工改为该配方。文档 `docs/04` §5.10 补充字段规格与配方。
- 无导出 API 变更，`api-surface.json` 相对 v1.7.19 不变；`docs/adopters.md` 采用证据仍为 0 条；ADR 见 [ADR-056](docs/adr/ADR-056-v1.7.19复审整改-CRUD生成器字段类型与软删除部分唯一索引.md)。

### 复审整改续二（N-08 外键与关联生成）

- **Added — make:crud 外键与 BelongsTo 生成**：`--field` 追加 `ref=table.column`、`belongs=Struct`、`ondelete=`/`onupdate=`（action: `cascade`/`restrict`/`set_null`/`set_default`/`no_action`）。迁移生成外键约束 `t.ForeignKey(...)`（按需带动作链），模型生成关联字段 `User *User \`db:"-" json:"-"\``，Service 注入 `orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](db))`；FK `int/bigint` 增加 `required`/`omitempty` 校验与样本。
- **边界**：`belongs` 目标模型须已生成在同一 `app/<moduleDir>/model` 包；Controller 响应 DTO 仍只含本表字段，关联加载由调用方显式 `Preload`/`WithAutoPreload` 控制；`HasMany`/`HasOne`/`ManyToMany` 与 UUID 主键目标模型仍需手工声明/选项。无导出 API 变更，`api-surface.json` 不变；`docs/adopters.md` 仍为 0 条；ADR 见 [ADR-057](docs/adr/ADR-057-v1.7.19复审整改-CRUD生成器外键与BelongsTo关联.md)。

### 升级说明（v1.7.20）

- 默认错误日志（N-06）：`DefaultErrorHandler` 的 4xx 错误日志由 `Warn` 调整为 `Info`，5xx 保持 `Error` + cause；`client_closed` 仍为 `Info`，`AccessLog` 的 4xx `Warn` 约定不变；日志采集/告警规则（`docs/06 §9`、`docs/observability.md`）需同步调整。
- `ScopeWhere` 写路径（N-02）：`Insert`/`InsertGetID`/`InsertAll` 携带 `ScopeWhere` 返回 `invalid_argument`；`Upsert` 的 `ScopeWhere` 列必须同时进入 `data` 与 `conflictCols` 且值匹配，否则 `invalid_argument`（不再静默忽略）；`Update/Delete/Increment` 空条件 panic 契约不变。
- 空分组（N-05）：`WhereGroup`/`WhereOrGroup` 未添加任何条件时返回 `invalid_argument`，依赖静默忽略空分组的调用方需显式跳过空分组。
- Schema 索引默认命名（N-01）：schema 限定表默认索引名取表基名，超过 63 字节截断并附加 8 位 SHA-256 hex 后缀；显式 `.Name()` 不变。
- `make:crud`（N-08）：`:unique` 由列级 `UNIQUE` 改为 `t.UniqueIndex(...).Where("deleted_at IS NULL")` 部分唯一索引；`--field` 支持 `decimal/uuid/time/jsonb`、`ref=table.col`、`belongs=Struct` 与 `ondelete/onupdate`；已有项目需重新生成 CRUD/迁移才生效。Controller 响应 DTO 仍只含本表字段，关联加载由调用方显式 `Preload`/`WithAutoPreload` 控制。
- 新增导出 API（ADR-053/054，增量非 BREAKING）：`schedule.Runner.WithShutdownTimeout`、`audit.WithApp`、`queue.BatchClaimer`（PG/Redis `ClaimBatch`）、`cache/memory.NewWithOptions`/`WithMaxEntries`/`Option`、`database.WithOnCommitOverflowLimit`；`api-surface.json` 相对 v1.7.19 仅新增 8 个符号。

## [v1.7.19] — 替代发布：v1.7.18 评审整改与治理收尾（CI lint/mkdocs 修复）

> 本版本替代 v1.7.18（v1.7.18 标签因 CI `golangci-lint` 与 `mkdocs build --strict` 门禁失败未完成 Release；标签保留不移动）。内容包含 v1.7.18 全部变更与 CI 修复。

### Fixed

- **CI lint 修复**：修复 `ineffassign`（`orm/tenant_test.go`、`orm/update.go`、`orm/version.go`）、`staticcheck`（`database/scan.go` 错误文案首字母、`orm/nplusone_test.go`/`tenant/tenant_test.go` 传入 nil Context、`orm/version_patch_test.go` 空分支）与 `unused`（`database/scan_test.go` 未使用字段）；本地 `golangci-lint run` 0 issues。
- **mkdocs 严格链接修复**：`docs/01-产品需求与总体规划.md` 采用台账链接由 `../adopters.md` 改为同目录 `adopters.md`，`mkdocs build --strict` 通过。

### 升级说明（v1.7.19）

- 与 v1.7.18 相同（见下方 v1.7.18 段落）；v1.7.19 标签发布时本补丁仅修复 CI lint 与文档链接，无运行时代码/API 行为变化；`api-surface.json` 相对 v1.7.17 基线仍为 0 移除/0 签名变更/159 新增。v1.7.19 之后的复核/复审整改见 `[v1.7.20]` 段落（ADR-053–057）。

## [v1.7.18] — 评审整改与治理收尾（ADR-041–052）

> 说明：v1.7.18 发布因 CI lint 与 mkdocs 严格链接门禁失败未完成发布，标签保留不移动；由 v1.7.19 替代发布。

> 发布版本 v1.7.18（2026-12-19）：完成《RiseGo Framework 定位契合度评审报告》（工作区报告 `review-2026-12-18.md`，位于仓库外 docs/，不随本仓库分发）的缺陷整改与能力缺口治理——ORM 映射/默认值/乐观锁/类型化写路径、多租户行级隔离、QueryBuilder 高级查询与 Schema Builder 扩展、ORM 声明式关系/N+1、可选 `idempotency` 包、DB/Queue OTel span、OnCommit 溢出策略/失败观测、PostgreSQL 高级能力配方、v2 清退路线、Go 最低 1.27 策略、`view/i18n` 最小适配与文档/采用台账治理；`api-surface.json` 相对 v1.7.17 基线 0 移除/0 签名变更/159 新增，1.x 兼容。

### Fixed

- **ORM 整数映射（R-01）**：`setValue` 补齐 PostgreSQL `int2/int4/int8` 驱动值（`int16/int32/int64` 等）到 Go 有符号/无符号整型的转换，拒绝负值转无符号并按目标位宽检查溢出；修复 `SMALLINT` 映射到 `int` 字段失败。
- **ORM 指针模型构造拒绝（R-02）**：`orm.New[*T]` 等指针类型参数现于构造期 panic 并提示使用 `orm.New[T]`，不再在首次读取行时 panic。
- **默认错误日志（R-03）**：`DefaultErrorHandler` 统一记录错误日志：4xx（含校验 422）`Warn`、5xx `Error`，字段包含 `error_code`/`message`/`cause`/`request_id`；`cause` 展开完整错误链（支持 `errors.Join`）且仅日志可见，响应仍脱敏；`*http.MaxBytesError` 日志 `error_code` 与 413 响应一致为 `payload_too_large`。
- **校验字段名（R-04）**：`validate.Struct` 注册 tag 名解析，校验错误 `Field` 与消息改用 `json` → `form` → Go 字段名，修复返回大写 Go 字段名问题。
- **ORM 默认值语义（R-05）**：模型字段支持 `default:"<literal>"` 标签；`Create` 对零值默认列省略并由数据库 `DEFAULT` 生效，经 `INSERT ... RETURNING` 回填模型；`Save` 更新仍写全列可显式清零；`CreateAll` 仅当所有行零值时省略该列；生成 CRUD 的 `status` 附带 `default:"1"`。
- **make:crud 字段规格（R-06）**：新增 `--field name:type[:size][:min=N][:default=V][:unique]`（type: `string/text/int/bigint/bool`），模板按字段动态生成 model/migration/validate/validate_test/service/controller；缺省保持 username/email/status 兼容；生成 Controller 使用 `ParamInt64E`，多 CRUD 不再因 `itoa` 重名冲突。
- **OnCommit 队列满降级（R-07）**：有界执行器队列满时降级为独立 goroutine 执行并记 Warn（不丢弃、不阻塞提交，仍计入 `WaitOnCommit`/`Close` 等待）；`OnCommit`/`DispatchAfterCommit` 明确进程内非关键副作用边界与 `queue.DispatchTx` 引导。
- **严格输入读取器（R-10）**：新增 `(*Context).ParamInt64E`/`PostInt64E` 返回 error；JSON `float64` 校验整数性与 int64 范围（拒绝小数/NaN/Inf/溢出）；旧读取器保持 0 回退兼容且不再截断失真。
- **Recover 错误回传（R-12）**：`middleware.Recover` 写出 500 后仍返回 `*errs.Error`，AccessLog/Metrics/Trace 可记录 `error_code=internal_error`，外层 `wrapMapped` 不重复写响应。
- **API 面规则与 weak map 清理（R-11）**：`internal/apisurface` 导出结构体签名仅记录导出字段（旧基线自动规范化比较，不误报签名变更）；移除 `orm` 预加载/Builder With、`queue` 停机宽限、`schedule` 状态、`session/memory` 清扫节流的 weak map 旁路，改为未导出字段；`database.quoteCache` 改为有界缓存（上限 4096，超限清空重建）。
- **ORM 加载键边界（R-13）**：`keyAt` 无符号整数安全转换/溢出返回 `invalid_argument`（不再 panic）；`LoadHasMany`/`LoadBelongsTo`/`LoadHasOne`/`LoadManyToMany`（含 string 变体）统一跳过零值父键且不发 SQL；子外键列校验在空父集合时也生效；清理未使用泛型参数/标识符变量。
- **ORM 终结预加载一致性（R-13）**：`CursorPaginate` 现在在裁剪与游标编码后执行 `.With`/`Preload`/自动关系（修复静默忽略）；`First` 无行时先校验名称再返回 `NotFound`；Get/First/Paginate/Cursor 共享加载计划，自动关系先于命名预加载器；自定义投影（Field/Distinct/Join/GroupBy/Having）同时请求关系加载返回 `invalid_argument`。

### Added

- **QueryBuilder 核心扩展（R-13）**：新增 `WhereGroup`/`WhereOrGroup`、`Distinct`（`DISTINCT ON`）、`GroupBy`、`Having`/`HavingRaw`、`ForUpdate`/`ForShare`，ORM `Builder[T]` 同步透传；`WhereRaw` 允许无占位符静态片段（占位符数量校验保持）。
- **类型化原生查询（R-13）**：新增 `database.Scan[T](Rows)` 与 `database.QueryAs[T](ctx, exec, sql, args...)`，按 `db` 标签/snake_case 映射结构体切片，支持嵌入展平、标量/time/`sql.Scanner`/`driver.Valuer`/UUID/NULL，未知列忽略。
- **Schema Builder 约束与注释（R-13，ADR-044）**：新增表级 `Index`/`UniqueIndex`（链式 `.Unique()`/`.Name()`/`.Where()` 支持复合/唯一/部分索引）、`ForeignKey`/`ForeignKeys`（`.OnDelete`/`.OnUpdate` 动作白名单）、`Check`/`CheckNamed`、`Table.Comment`/`Column.Comment`（`COMMENT ON TABLE/COLUMN`），表达式拒绝分号/注释注入序列。
- **DB/Queue OTel span（R-13，ADR-044）**：DB/Tx/QueryBuilder 查询与执行生成 `db.query`/`db.exec` client span（`db.system`/`db.operation`/`db.sql.table`/`db.statement`）；`queue.Dispatch`/`DispatchTx` 生成 `queue.publish` producer span 并在未显式设置 trace id 时继承当前 span TraceID；worker `process` 生成 `queue.process` consumer span（`messaging.*`、`risego.queue.trace_id`、`risego.queue.result`）。
- **QueryBuilder 高级查询（R-13，ADR-045）**：新增子查询条件 `WhereInSubquery`/`WhereNotInSubquery`/`WhereExists`/`WhereNotExists`/`WhereColumn`，非递归 CTE `With(name, sub)`，`Union`/`UnionAll` 产生的 `CompoundQuery`（排序/分页/构建/执行），以及受控窗口函数 `WindowFunc`/`NewWindow`/`SelectWindow`（PARTITION BY/ORDER BY/偏移/别名）；统一 `renderCtx` 共享占位符流、冻结嵌入节点、Clone 递归深拷贝；ORM `Builder` 透传子查询条件与 `WithCTE`。
- **ORM 声明式关系与自动预加载（R-13，ADR-046）**：新增 `WithHasMany`/`WithHasOne`/`WithBelongsTo`/`WithManyToMany`/`WithAutoPreload` 仓储选项与 `Builder.Preload`/`WithAutoPreload`/`WithoutAutoPreload`；构造期校验字段（必须 `db:"-"`/`[]C`/`*C`）与键/列，加载时子仓储重绑父执行器并禁用子仓储自动关系（单层不级联）；默认自动预加载关闭；HasMany/M2M 无匹配空非 nil 切片、HasOne/BelongsTo 为 nil。
- **ORM 读路径 N+1 Tracker（R-13，ADR-046）**：新增 `TrackNPlusOne`/`WithNPlusOneThreshold`/`WithNPlusOneMaxArgs`/`NPlusOneTracker`/`NPlusOneReport`/`NPlusOneGroup`；归一化 SQL 指纹不含参数值，线程安全、最多 256 组，仅采集 `Repository.queryRows` 读路径（Get/First/Paginate/Cursor/Find/Load*/关系加载），只报告不阻断。
- **可选顶层幂等包（R-13，ADR-047）**：新增 `idempotency` 包：`EnsureTable`、`HashRequest`、`Run`/`RunTx`（`(scope,key)` 复合唯一、事务内状态机、载荷哈希冲突/未完成记录哨兵、BYTEA 响应重放）、`Cleanup`（scope/单次 1000 行上限）、`WithTable`/`WithScope`；不依赖根包、不提供隐式 HTTP 中间件。
- **pluginApps 弱表移除（R-11，ADR-047）**：`App` 新增 `ClaimPluginRegistration()` 桥接方法（未导出原子字段），`plugin.Register` 在入参校验后抢占单次注册名额；删除 `pluginApps` 弱引用表与 `runtime.AddCleanup`，保留并发/失败占用/入参不占用语义。
- **窗口固定 frame（R-13，ADR-047）**：`WindowExpr` 新增 `RowsBetween`/`RangeBetween`、`WindowFrameMode`/`WindowFrameBound` 构造器（`WindowUnboundedPreceding/WindowCurrentRow/WindowPreceding/WindowFollowing/WindowUnboundedFollowing`），支持 `ROWS/RANGE BETWEEN` 校验与字面量渲染，不改变占位符/参数。
- **多租户行级自动隔离（R-13，ADR-048）**：新增顶层 `tenant` 包（`ID`/`Validate`/`WithID`/`FromContext`/`Require`/`Scope`/`UniqueKey`，缺失/非法租户 fail-closed `unauthorized`）；`Context.TenantID()`/`SetTenantID()` 与 `middleware.TenantFromClaim(claim)`/`RequireTenant()`（仅信任已认证主体 string claim 或自定义认证写入的标准 ctx，不信任 `X-Tenant-ID`）；`TokenAuth` 将 JWT `Extra` 复制到 `Principal.Extra`；`database.QueryBuilder.ScopeWhere` 受保护 AND 作用域条件（`WhereOr` 无法绕过，Clone 深拷贝）；ORM `WithTenantColumn[T](col)`/`WithTenant[T](cols...)` 构造期校验并自动隔离读/写全路径（`Query`/`Find`/`Count`/`Paginate`/`CursorPaginate`/`Create`/`CreateAll`/`Save`/`UpdateByID(s)`/`Delete`/`DeleteByIDs`/`Restore`/`Upsert`/`Increment`/`Decrement` 与关联子查询），自动填充/校验租户（钩子可见且篡改被拒）、禁止更新租户列、`Upsert` 冲突列须含租户列、`Builder.ScopeWhere` 支持连接表作用域；真实 PostgreSQL 集成覆盖跨租户读/写/更新/删除/恢复/Upsert 隔离与 OR 绕过防线。

- **ORM 变更列/乐观锁/类型化写（ADR-049）**：新增 `WithVersionColumn[T](col)` 显式乐观锁（`Save`/`UpdateByID` 期望版本、`version = version + 1` + `RETURNING version` 回填、冲突 `conflict`/409 与不存在 `not_found` 分类；版本化仓储拒绝 `UpdateByIDs`/Builder `Upsert/Increment/Decrement`）；新增 `WriteOption`/`ExpectVersion`、`UpdateChanged`（before/after 差异列更新）、`Optional[T]`（未设置/Some/Null 三态）/`Patch[T]`/`PatchOf`/`UpdatePatch`、`FieldSet[T]`/`FieldsOf`/`UpdateFields` 类型化写 API；未配置版本列时既有 SQL/行为不变。新增 `orm/version_patch_test.go` 与 `orm/version_integration_test.go`（真实 PG 并发/回滚/租户/软删除/UUID）。
- **OnCommit 溢出策略与失败观测（ADR-050）**：新增 `OnCommitOverflow`（默认 goroutine 降级/显式 `OnCommitOverflowSync` 同步降级）、`WithOnCommitOverflow`、`OnCommitFailure`、`WithOnCommitFailureHandler`、`(*Tx).OnCommitError` 与 `event.WithErrorHandler`；保持既有签名/默认语义、嵌套 savepoint 合并/丢弃与进程内尽力交付边界，失败/panic 可通过观察器感知并记日志。
- **view i18n 最小适配（ADR-052）**：新增可选 `view/i18n` 子包，`Funcs(tr lang.Translator, defaultLocale ...string)` 返回 `template.FuncMap` 注册 `t(locale, code, fallback)`；不改 `view.Config` 布局/不引入全局 locale/保持 html/template 自动转义（S02）；文档新增 `docs/template/i18n.md` 与 `docs/template/components.md`（组件=include+extend/block 最小边界）。

### Changed

- **文档状态（R-09）**：`docs/01–06` 状态头更新为现行维护（版本同步 v1.7.19），清理 M0/M1 前置表述；`cmd/rise` 新增文档状态一致性守卫。
- **评审 R-08 撤回**：`Argon2id` 为标准拼写且字节级核对无误，不修改文档/快照，评审报告标注误报撤回。
- **治理范围（ADR-042）**：完成评审报告 P1/P2 中的 R-05/R-06/R-07/R-10/R-12；同步 docs/03、04、06、observability、README 与生成器用法。
- **第三阶段治理范围（ADR-043）**：完成 R-11（API 面规则、weak map 旁路清理、有界 quoteCache）与 R-13 查询能力核心子集（QueryBuilder 扩展与类型化 Scan）；R-13 其余能力（ORM 声明式关系与 N+1 检测、内置幂等键、多租户自动隔离）及 `pluginApps` 跨包弱引用登记保留后续规划。
- **第三阶段续（ADR-044）**：完成 R-13 的 Schema Builder 约束/索引/注释与 DB/Queue OTel span；剩余 R-13 能力（ORM 声明式关系与 N+1 检测、内置幂等键、多租户自动隔离、QueryBuilder 子查询/CTE/UNION）保留后续规划。
- **第四阶段（ADR-045）**：完成 R-13 QueryBuilder 子查询/CTE/UNION/窗口表达式核心子集与 ORM 条件/CTE 透传；剩余 R-13 能力（ORM 声明式关系与 N+1 检测、内置幂等键、多租户自动隔离）及 `pluginApps` 残留保留后续规划。
- **第五阶段（ADR-046）**：完成 R-13 ORM 声明式关系、自动/显式预加载终结器、键/零键/uint 边界修复与请求级 N+1 Tracker；剩余 R-13 能力（内置幂等键、多租户自动隔离）、窗口 frame 及 `pluginApps` 残留保留后续规划。
- **第六阶段（ADR-047）**：完成可选顶层 `idempotency` 事务型包（scope+key 复合唯一/清理/重放）、`pluginApps` 弱表移除（App 内聚状态 + `ClaimPluginRegistration`）与窗口固定 `ROWS/RANGE` frame；多租户行级自动隔离保留下一阶段。
- **第七阶段（ADR-048）**：完成多租户行级自动隔离（`tenant` 包、`Context` 租户字段、`TenantFromClaim`/`RequireTenant` 中间件、`database.ScopeWhere` 受保护条件、ORM 全读写路径自动隔离与关联加载、`Builder.ScopeWhere` 连接表作用域及真实 PG 集成测试）；Join 附加表/原生 SQL/中间表靠调用方显式条件。

- **第八至第十阶段治理范围（ADR-049–052）**：完成 ORM 变更列/乐观锁/类型化写、OnCommit 可配置溢出与失败/事件观测、PG 高级能力评估与配方（COPY/LISTEN/NOTIFY/全文检索/pgvector，不扩核心 API）、v2 清退路线、Go 最低版本坚持 1.27 的策略与文档守卫、采用空台账与对外表述校正、view i18n/组件最小适配及标识符 panic 边界说明；v1.7.18 保持候选未发布（`Version`/tag/CHANGELOG 正式标题不变）。
- **文档校正（ADR-050/052）**：修正 OnCommit 队列满“丢弃”旧表述（实际为降级执行，不丢弃）、移除 `docs/04` 中已删除的 `NewFromQueryExecer`、更正插件包级注册表已随 ADR-047 移除；`docs/02`/`README`/ADR 索引更新至 052；Go 1.27 支持策略在 README/docs/01/05/release-checklist/CONTRIBUTING/docs/en/support 统一并加一致性测试。

### 升级说明

- 校验失败响应的 `data.fields[].field` 与消息前缀由 Go 字段名改为请求字段名（`json` → `form` → Go 字段名）；依赖旧大写字段名的前端/测试请同步。
- 默认错误日志新增 `message`、`cause` 字段并移除 `msg` 键；4xx 记 Warn、5xx 记 Error；日志采集与告警规则需同步（`docs/06 §9`、`docs/observability.md`）。
- `orm.New[*T]` 由读取时 panic 改为构造期 panic；请改用值类型参数 `orm.New[T]`。
- ORM `Create` 对带 `default` 标签且零值的字段不再显式写 0（由数据库默认值生效并回填）；未添加标签的模型行为不变。`CreateAll` 仅在所有行同列均为零值时省略，混合行保留该列显式写入。
- `make:crud` 未传 `--field` 时仍生成 username/email/status；传 `--field` 生成任意字段，需重新生成已有 CRUD 才获得新模板行为。
- `OnCommit` 队列满由丢弃改为降级执行，高负载下可能产生额外 goroutine；关键持久事件请使用 `queue.DispatchTx`。
- 新增增量 API：`(*Context).ParamInt64E`、`(*Context).PostInt64E`（非 BREAKING）；`ParamInt64`/`PostInt64` 保留 0 回退兼容，但 `PostInt64` 对 JSON 小数/越界值现返回 0（此前截断/失真）。
- `middleware.Recover` 恢复 panic 后向观测链返回错误对象（响应仍为 500 脱敏包络）；若自定义中间件依赖 panic 时 `err==nil` 需适配。
- 新增增量 API（ADR-043）：`database.Scan[T]`、`database.QueryAs[T]`、`QueryBuilder` 与 ORM `Builder` 的分组/聚合/行锁方法；`api-surface.json` 按“导出结构体仅记录导出字段”规则重新生成，旧基线 diff 仍为 0 移除/0 签名变更。
- `WhereRaw("静态片段")` 不再要求“凑参数”，无占位符时可省略绑定参数；含 `?` 时占位符数量仍需与参数严格匹配。
- 在导出结构体中增加未导出字段不再触发 API 面签名变更；导出字段与函数签名变更仍受 1.x 兼容门禁约束。
- Schema Builder 新增类型/方法（`Index`/`ForeignKey` 等）为增量 API；`Create` 回调内链式声明索引/外键后在建表后统一生成 DDL，需重新生成 CRUD/迁移代码以使用新能力。
- 安装 OTel TracerProvider 后自动产生 DB/Queue span；未安装 SDK 时零开销 noop。Queue 投递未显式 `WithTraceID` 时会从当前 span 自动提取 TraceID 写入任务记录。
- 新增 QueryBuilder 高级 API（子查询条件、`With` CTE、`CompoundQuery.Union/UnionAll`、`WindowFunc`/`NewWindow/SelectWindow`）与 ORM `Builder` 透传（`WithCTE` 等）；子查询/CTE/UNION 分支必须显式 `Limit`/`Page`/`NoLimit`，写操作与 `Count`/聚合遇 CTE/窗口会返回 `invalid_argument`。
- 窗口表达式仅支持枚举函数（`ROW_NUMBER/RANK/DENSE_RANK/SUM/AVG/COUNT/MIN/MAX/LAG/LEAD`）+ `PARTITION BY` + `ORDER BY` + `As(alias)` + 固定 `ROWS/RANGE BETWEEN` frame（`WindowFrameBound` 构造器，非负偏移字面量输出、不绑定参数；RANGE 带偏移须恰一个 ORDER BY，列类型匹配留执行期）；UNION 分支/子查询拒绝行锁。
- `Clone` 现在递归深拷贝条件分组与子查询节点；通过 `With`/子查询/Union 嵌入后修改原构建器不再影响已冻结查询。
- ORM 终结行为变化（ADR-046）：`CursorPaginate` 现在执行已注册的 `.With`/`Preload`/自动关系；`First` 无行且存在未注册 With/关系时优先返回 `invalid_argument`；零值父键在任何 `Load*`/声明式关系下跳过查询（不再查询 0）；无符号父键超 MaxInt64 返回 `invalid_argument` 而非 panic。
- 声明式关系字段必须 `db:"-"` 且精确为 `[]C` 或 `*C`；非法配置在 `orm.New` 构造期 panic。`WithAutoPreload` 默认关闭，可按查询使用 `.Preload("Field")` 或 `.WithoutAutoPreload()`；自定义投影与关系加载同时使用会被拒绝。
- N+1 Tracker 仅在 `TrackNPlusOne` 返回的 ctx 上统计 ORM 读查询（`Repository.queryRows`），不统计写操作、Count、原生 DB.Query/Raw；报告只包含归一化 SQL 形态与计数，不含绑定参数值。
- 新增可选顶层 `idempotency` 包（增量 API，无默认表/无自动 HTTP 中间件）：使用 `EnsureTable`/`Run`/`RunTx`/`Cleanup`；默认表 `rise_idempotency_keys` 以 `(scope,key)` 复合主键隔离租户/用户域；幂等记录、业务写与 `DispatchTx` 必须在同一事务内，`RunTx` 调用方 MUST 将错误返回事务；`Cleanup` 单次最多 1000 行。
- 窗口固定 frame 为增量 API（`WindowFrameMode`/`WindowFrameBound`/`RowsBetween`/`RangeBetween`），未设置 frame 时输出与旧版逐字节一致；`RANGE` 数值/区间偏移要求恰一个 ORDER BY 列，排序列类型匹配在执行期由 PostgreSQL 校验。
- `App` 新增增量桥接方法 `ClaimPluginRegistration()`（供 `plugin.Register` 内部使用）；移除 `pluginApps` 包级弱表后注册占用状态随 App 生命周期内聚，现有错误码与失败占用/入参不占用语义不变。
- 多租户为显式启用能力（ADR-048）：新增 `tenant` 包、`Context.TenantID/SetTenantID`、`middleware.TenantFromClaim/RequireTenant`、`orm.WithTenantColumn/WithTenant`、`orm.Builder.ScopeWhere`、`database.QueryBuilder.ScopeWhere`（全部增量 API，非 BREAKING）；未使用 `WithTenantColumn` 的仓储行为不变。租户仓储缺失/非法租户返回 `unauthorized` 401 且不执行 SQL，跨租户写入 403、跨租户更新/删除/恢复 0 行返回 `ErrNotFound`；`Join` 被连接表须用 `ScopeWhere` 显式加租户条件；原生 `DB.Query/Raw/Exec`、`LoadManyToMany` 中间表与未声明租户外键须调用方自行隔离；后台任务使用租户仓储时必须在任务 ctx 通过 `tenant.WithID` 携带租户。

- 新增 ORM 乐观锁/类型化写 API（全部增量，非 BREAKING）：仅启用 `WithVersionColumn` 的仓储改变 `Save`/`UpdateByID` 更新语义（要求期望版本、0 行冲突返回 `conflict` 409、版本递增回填，`UpdateByIDs` 与 Builder `Upsert/Increment/Decrement` 拒绝）；新 API `UpdateChanged`/`UpdatePatch`/`UpdateFields` 不提供钩子时按列值直接更新，提供钩子时加载行执行 `BeforeUpdate` 并只回写涉及列；文档说明浅拷贝/`reflect.DeepEqual` 边界。未启用版本列仓储 SQL 逐字不变。
- 新增 OnCommit/事件增量 API（非 BREAKING）：默认行为仍为 goroutine 降级；`OnCommitOverflowSync` 为显式 opt-in，会在提交返回路径内联执行降级回调；`OnCommitError`/失败观察器与 `event.WithErrorHandler` 仅报告失败，不改变事务提交结果；关键持久事件仍使用 `queue.DispatchTx`。
- Go 支持策略保持最低 1.27（不降级、CI 1.27.x `GOTOOLCHAIN=local`）；`view/i18n` 为新增可选包（`view` 依赖允许 `lang`），不改变既有 `view.Config`/`Render` 签名；采用台账 `docs/adopters.md` 当前 0 条待验证，对外表述不再把目标写成现状。

## [v1.7.17] — CI MinIO 源码安装修复

> 发布版本 v1.7.17：修复 v1.7.16 中第三方 MinIO 镜像对 CI runner 返回 403 的问题，改用官方推荐的固定版本 AGPL 源码安装。无 API 变更。

### Fixed（CI）

- **MinIO 安装源**：`dl.min.io/server/minio/...` 全站 410、`/aistor/minio/...` 需商业 license、第三方镜像对 GitHub Actions IP 返回 403；CI 改为 `GOBIN=/tmp/minio-bin go install github.com/minio/minio@v0.0.0-20260212201848-7aac2a2c5b7c`，固定归档前最后一个社区版提交，实测 `TestS3RealEndpoint` 通过。

## [v1.7.16] — CI MinIO 下载源修复、公开只读 API 与 OpenAPI 安全声明

> 发布版本 v1.7.16：CI 真实 S3 集成改用固定版本的 AGPL MinIO 源码安装；blog-api 开放博客列表/详情只读接口；OpenAPI `security` 输出改为标准对象数组并支持操作级显式关闭。无 API 移除或签名变更。

### Fixed

- **路由根路径精确匹配**：`Router.register` 注册到 `http.ServeMux` 时对尾部 `/` 追加 `{$}`（`/` → `/{$}`、`/a/` → `/a/{$}`），修复 `GET /` 作为 ServeMux 子树通配兜底所有未匹配 GET 的问题；未知路径现返回 404 JSON 包络而非 Web 首页，与“尾部斜杠默认严格匹配”契约一致（ADR-039 补充）。

### Changed

- **blog-api 示例**：`/api/v1` 分组根路径新增接口索引 JSON（受 RBAC 中间件保护，未带 Token 返回 401 JSON）；`GET /api/v1/posts`（首页列表）与 `GET /api/v1/posts/{id}`（详情）改为公开只读不校验 Bearer JWT，其余 API 仍需认证；README/OpenAPI 同步（公开操作 `security: []`）。

### 路由复审整改（ADR-040）

- **Security/Fixed**：`WithTrailingSlashRedirect` 拒绝反斜杠/控制字符/协议相对路径且仅目标存在路由时重定向，GET/HEAD 301、其他方法 308，修复开放重定向与对不存在路径的 301。
- **Fixed**：405 判定严格区分 `/a` 与 `/a/`（`POST /a/` → 404）、支持 `{path...}` 多段通配（深层静态路径方法不允许 → 405 + `Allow`）；分组前缀规范化（`/api/` 不再产生 `/api//...` panic）；构建完成后禁止注册/修改路由（`ensureMutable` 复用 App 状态，防并发写与 405 索引过期）；命名路由 `{path...}` 反向生成与非法段校验；`Static` 拒绝根/空 prefix、`/prefix/` 与 `/prefix` 一致尝试 index；`ParamInt64` 兼容语义补充 godoc。
- **Added（增量 API）**：`(*Group).Head`、`(*Group).Options`、`(*Group).Group`（继承父前缀与父中间件快照）、`(*Group).Static`。

### Fixed（CI）

- **MinIO 下载源**：`dl.min.io/server/minio/...` 全站 410；`dl.min.io/aistor/minio/...` 是商业 AIStor 构建，无 license 时健康检查仍返回 200 但所有 S3 操作被拒（`Put` 报 `写入失败`）；第三方镜像对 CI IP 返回 403。CI 真实 S3 集成按官方推荐改为固定版本源码安装 `go install github.com/minio/minio@v0.0.0-20260212201848-7aac2a2c5b7c`（AGPL 社区版，避免预编译包与 `@latest` 漂移），就绪检查改用 `/minio/health/ready`，失败时输出服务端日志；集成测试不再吞掉 `CreateBucket` 错误并展示底层错误链。
- **性能基准门禁**：`scripts/bench-check.sh` 在 CI 使用同一 runner 的配对基线（`BENCH_BASE_REF`：PR base / push before；release workflow_call 回退 `HEAD^`），本地无配对基线回退静态 `docs/perf-baseline.txt`，避免跨机器噪声误报；回归阈值统一为 15%（与脚本既有容差一致）。

## [v1.7.15] — 能力缺口整改与第二轮复审修复（ADR-038/ADR-039）

> 发布版本 v1.7.15：相对 v1.7.14 仅新增导出符号（api-surface diff：0 移除、0 签名变更，新增 62）；含 ADR-038 能力整改与 ADR-039 复审修复。

### Added

- **Starter 日志与 OTel 接线**：`config/log.yaml`（format/level，env `RISEGO_LOG_FORMAT`/`RISEGO_LOG_LEVEL`）装配 slog JSON/Text 并用于 `WithLogger`/`AccessLog`，非法值启动失败；设置 `OTEL_EXPORTER_OTLP_ENDPOINT` 时安装 OTLP/HTTP TracerProvider（`OTEL_TRACES_SAMPLER_ARG` 0..1 采样）并注册 `StageFlush` Shutdown，未设置 no-op。
- **运维 CLI**：`queue.Worker.RunOnce`、`schedule.Runner.RunOnce`；`queue:work --once`、`schedule:run --once`；`doctor --config` 按 starter 七件套内置结构严格校验未知字段/枚举/数值。
- **调度增强**：`Runner.Cron`（标准 5 字段 `* , - /`，日/周受限取 OR）、`WithLastRunStore(cache.Store)` 计划槽位持久化去重（重启/多实例）、`schedule/pgrecorder`（`EnsureTable`/`New`/`Recorder`，表 `rise_schedule_runs`）。
- **ORM 增量**：`LoadManyToMany`/`LoadManyToManyStr`；命名预加载 `Preloader[T]`、`WithPreloader`、`Builder.With`（Get/First/Paginate 终结后执行）；`decimal.Decimal` 字段经 `driver.Valuer` 文本回退默认兼容读写。
- **Session/Cache**：`Session.Flash`/`GetFlash`/`Flashes`（下个请求可见一次）；`cache.WithJitter`（正 TTL ±ratio，Forever 不变）、`cache.WithObserver`/`ObserverFunc`；session/memory 惰性清扫过期条目。
- **OpenAPI**：`Document` 构建器（`NewDocument`/`Add`/`DefineSchema`/`SetServers`/`AddSecurityScheme`/`SetSecurity`/`Spec`/`JSON`/`Handler`/`ValidateRouter`），支持 components/schemas `$ref`、多状态码、请求体可选与安全方案；`SchemaOf` 识别 `validate` 的 `oneof/email/url/uuid`；blog-api 新增 `/openapi.json` 示例与路由一致性测试。
- **插件**：可选 `plugin.Dependent`（`Dependencies() []string`）依赖拓扑排序；缺失/循环/空依赖返回 `invalid_argument`。
- **存储/邮件**：`storage.WithMaxBytes`/`storage.MaxBytes`（local/s3 超限拒绝并清理半成品）；local 文件 0600/子目录 0700；S3 真实端点集成测试（env gated）；`mail.RetryPolicy` 与 `smtp.NewWithPolicy`（瞬时网络/4xx 重试，5xx/取消不重试）。
- **AI Skills**：新增 4 个（observability/schedule/cache-session/storage-mail）并扩充既有 12 个，共 16 个（skillcheck 140 引用）。
- **测试与文档**：队列终态失败指标、PG 多 Worker soak、队列/调度 CLI 端到端、调度 PG/Redis 多实例去重、ORM 钩子/Preloader/M2M/decimal、Session Flash、Cache 抖动/观测、存储上限/权限、邮件重试集成或单元测试；新增 ADR-038、`docs/audit-2026-12-18.md`、observability/03/04/coverage 与 README 同步。

### Changed（行为变更）

- **队列指标 result 语义**：达到 `MaxAttempts` 归档终态记 `failed`（原误记 `retry`），未达上限记 `retry`；投递侧保持 `enqueued`/`enqueue_failed`。依赖该标签的监控/告警需同步调整。
- **ORM 钩子覆盖矩阵**：`CreateAll`（逐项 Before/AfterCreate）、`UpdateByID`/`UpdateByIDs`（仅存在行 Before/AfterUpdate；BeforeUpdate 对 data 涉及列的修改回写 UPDATE）、`DeleteByIDs`（仅存在行 Before/AfterDelete）、`Builder.Upsert`（先 BeforeCreate+BeforeUpdate，SQL 后按 `RETURNING (xmax = 0)` 执行 AfterCreate/AfterUpdate；DO NOTHING 未写入不触发 After）现触发钩子；未注册钩子的调用路径保持原单条 SQL。
- **调度**：`Cron` 与槽位去重为显式注册能力，默认行为不变；`schedule.Runner` 状态改为内部 weak map 保存（不改变导出结构布局）。

### Fixed

- Starter 日志配置（log.yaml）此前未实际读取，现按配置生效；OTel 文档宣称的 Provider 装配落地为可选实现并明确 DB/Queue span 边界。
- `docs/coverage.md` 覆盖率表与基线漂移同步；文档中事务/队列/插件/OpenAPI/存储/邮件/MVC 的过时或过誉表述按 2026-12-18 复核结论修正。

### 升级说明

- 1.x API 兼容：仅新增导出符号与方法，无移除/改名/签名变更（`api-surface.json` 重新生成，diff 结果 0 移除/0 签名变更）。
- ORM 钩子行为变化与队列指标标签变化详见上；如依赖旧行为请调整业务或监控。
- `storage/s3` 真实联调需设置 `RISEGO_TEST_S3_ENDPOINT`/`RISEGO_TEST_S3_BUCKET` 并运行 `-tags integration`；未配置自动跳过。

### 第二轮复审整改（ADR-039）

- **Fixed**：Session Flash memory 嵌套 map 深拷贝与 CAS 冲突感知老化合并；ORM 带钩子更新保留 SQL NULL、`driver.Valuer` 同型直赋值/错误传播、预加载空结果名称校验；调度 Cron `N/step`/步长溢出、任务名缓存键安全编码、锁续期下界、槽位游标成功写入；队列 idle token 认领、取消按原 attempt 重排、`RunOnce` 排空与错误返回、`failed` 指标补 duration；SMTP 握手关闭连接与 DATA 阶段重试边界；Starter auth 配置模板/doctor/Skills/skillcheck；OpenAPI 引用校验与 validate 精确解析；cache/storage 数值溢出与 ctx 取消；session/memory 清扫节流与读路径 RLock。
- **Changed**：`Builder.Upsert` 回退为不触发钩子（恢复 ADR-037 契约；移除未发布 `UpsertReturning`）；`WithLastRunStore` 改单游标键且任务成功后写入；blog-api Web 路由启用 Session+CSRF（`_csrf` 表单字段）；新增 `pgrecorder.PruneBefore` 与索引；depguard 扩展 orm/cache/queue 禁依赖根包；CI 增加真实 MinIO S3 集成步骤。
- **Docs**：新增 ADR-039；修正 coverage 基线包数/旧结论、observability 标题编号、docs/04 钩子矩阵与签名、docs/03 ValidateRouter 单向语义、docs/02 可选集成包依赖说明、security-checklist 与 audit-2026-12-18 第二轮记录。

## [v1.7.14] — 修复登录路径计时测试偶发失败

### Fixed

- **crypt 恒定时间测试稳定性**：`TestConstantTimeLoginPath` 改用预热 + 逐次采样中位数替代平均值聚合，消除 `-short` 与全量并发下 GC/调度抖动导致的偶发误报；登录路径恒定时间语义未变。

## [v1.7.13] — 替代发布：框架侧 P0 治理与覆盖率门禁修复（ADR-037）

> 本版本替代 v1.7.12（因质量口径覆盖率门禁 `schedule` 未达基线而未完成 Release；标签保留不移动）。内容包含 v1.7.12 全部变更与 schedule 覆盖率确定性用例。

### Fixed

- **覆盖率门禁回归**：新增 `schedule/coverage_internal_test.go`，覆盖默认 `slogRecorder` skipped/error、`EveryMinute`/`Add` 校验、每日任务 `due` 分支与锁获取错误路径；`schedule` 覆盖率由 91.45% 提升至 **100%**，质量口径全仓 total **82.9%**，全部门禁通过。
- **嵌套事务边界加固（ADR-037）**：清理失败（`SAVEPOINT` 创建、`ROLLBACK TO SAVEPOINT`、`RELEASE SAVEPOINT` 失败）不再静默丢弃，错误通过 cause 链保留原始业务错误与清理错误（顶层 `internal_error`）；内层返回序列化冲突/死锁（40001/40P01）时保留 `db.deadlock` 供 `WithRetry` 识别，同时将根事务标记为 broken，外层即使捕获错误返回 nil，`DB.Transaction` 也会回滚并返回错误。普通内层错误保持 CORE-005 契约（调用方捕获后可提交、透传整体回滚）；嵌套 panic 清理失败同样阻止外层提交。清理使用独立 5s 超时（不随调用方 ctx 取消）。
- **Doctor PostgreSQL 版本检查**：`rise doctor` 的 `pingDB` 查询 `server_version_num`，低于 16 返回明确错误。
- **ORM After Hook 语义明确（不改变行为）**：godoc 与文档 04 §5.1 明确 Before/After 钩子失败语义、事务边界与写方法覆盖矩阵；补充 PostgreSQL 测试锁定非事务 After 错误不自动回滚、显式事务透传回滚、首错中止后续钩子。

### Changed

- **PostgreSQL 16/18 支持矩阵**：CI `integration` job 增加 `pg: ["16", "18"]` 双版本矩阵（集成测试与 `-race` 双版本执行，覆盖率棘轮仅 PG16）；文档同步为 PostgreSQL 16 / 18 验证矩阵。
- **Transactional Outbox 标准与示例**：`docs/queue-contract.md` 新增 §6 关键业务事件标准；`examples/blog-api` 的 `PostService.Create` 改为单事务写 post + `queue.DispatchTx`，新增集成测试验证投递失败回滚。
- **幂等规范与示例**：新增 `docs/idempotency.md` 与 `examples/idempotency/` 可运行示例及 PostgreSQL 测试；文档导航、`llms.txt`、README 索引同步。
- **文档与覆盖率**：`docs/adr/ADR-037`、`docs/audit-2026-12-17.md`、`mkdocs.yml` 导航与发布文档同步；本地 PG18 集成覆盖率 total 88.8%，质量口径 total 82.9%（schedule 100%）。

### Added

- 新增 PostgreSQL 18 集成/竞态回归测试（嵌套 40001 整体回滚、Doctor 版本校验、ORM After Hook 语义、blog-api Outbox 原子性、幂等示例）与 schedule 确定性单测；无新增导出 API 符号（`api-surface.json` 无变化）。

### 升级说明（v1.7.13）

- 与 v1.7.12 相同：**嵌套事务行为变化**——内层清理失败或返回 40001/40P01 时根事务不可提交，序列化冲突重试请用 `database.WithRetry` 包裹整个 `DB.Transaction`。
- **Doctor**：`rise doctor --database` 对 PostgreSQL <16 返回失败；支持矩阵为 16 / 18。
- **After Hook**：行为不变；非事务调用下 After 钩子返回错误时 SQL 已执行，请勿直接重试写入，需原子性时在显式事务内调用并透传错误。
- **API 兼容**：v1.7.13 为 1.x 增量兼容版本，无导出符号移除/改名/签名变更；替代未完成发布的 v1.7.12。

## [v1.7.12] — 框架侧 P0 治理（PostgreSQL 18 兼容、嵌套事务边界与 After Hook 契约，ADR-037）

### Fixed

- **嵌套事务边界加固（ADR-037）**：清理失败（`SAVEPOINT` 创建、`ROLLBACK TO SAVEPOINT`、`RELEASE SAVEPOINT` 失败）不再静默丢弃，错误通过 cause 链保留原始业务错误与清理错误（顶层 `internal_error`）；内层返回序列化冲突/死锁（40001/40P01）时保留 `db.deadlock` 供 `WithRetry` 识别，同时将根事务标记为 broken，外层即使捕获错误返回 nil，`DB.Transaction` 也会回滚并返回错误。普通内层错误保持 CORE-005 契约（调用方捕获后可提交、透传整体回滚）；嵌套 panic 清理失败同样阻止外层提交。清理使用独立 5s 超时（不随调用方 ctx 取消）。
- **SQL 事务/Doctor 版本检查**：`rise doctor` 的 `pingDB` 查询 `server_version_num`，PostgreSQL 低于 16 返回明确错误。
- **ORM After Hook 语义明确（不改变行为）**：godoc 与文档 04 §5.1 明确 Before/After 钩子失败语义、事务边界与写方法覆盖矩阵（`Create/Save/Delete/Restore` 触发；`CreateAll/UpdateByID/UpdateByIDs/DeleteByIDs/Builder.Upsert` 不触发）；补充 PostgreSQL 测试锁定“非事务 After 错误不自动回滚、显式事务透传回滚、首错中止后续钩子”。

### Changed

- **PostgreSQL 16/18 支持矩阵**：CI `integration` job 增加 `pg: ["16", "18"]` 双版本矩阵（集成测试与 `-race` 双版本执行，覆盖率棘轮仅 PG16）；README/docs/05/release-checklist/en quick-start 同步为 PostgreSQL 16 / 18 验证矩阵。
- **Transactional Outbox 标准与示例**：`docs/queue-contract.md` 新增 §6 关键业务事件标准（关键事件 MUST 显式事务内 `queue.DispatchTx`；MUST NOT 用 `event.Bus`/`tx.OnCommit`/先提交后投递）；`examples/blog-api` 的 `PostService.Create` 改为单事务写 post + `DispatchTx`，新增集成测试验证投递失败回滚。
- **幂等规范与示例**：新增 `docs/idempotency.md`（HTTP `Idempotency-Key`、消费端唯一键/CAS/inbox、支付回调/退款、`WithRetry`/事务组合、反模式）与 `examples/idempotency/` 可运行示例及 PostgreSQL 测试；文档导航、`llms.txt`、README 索引同步。
- **文档与覆盖率**：新增 ADR-037、`docs/audit-2026-12-17.md`、`mkdocs.yml` 导航（队列契约、幂等规范、审计 2026-12-17）；本地 PostgreSQL 18 集成覆盖率 total **88.8%**（cache 85.54 / database 89.61 / migrate 86.56 / orm 89.91 / queue 89.59 / session 87.56，均高于基线）。

### Added

- 新增 PostgreSQL 18 集成/竞态回归测试（嵌套 40001 整体回滚、Doctor 版本校验、ORM After Hook 语义、blog-api Outbox 原子性、幂等示例）；无新增导出 API 符号（`api-surface.json` 无变化）。

### 升级说明（v1.7.12）

- **嵌套事务行为变化**：内层清理失败或返回 40001/40P01 时，根事务进入不可提交状态，外层捕获错误后也无法提交；需要重试序列化冲突时请用 `database.WithRetry` 包裹整个 `DB.Transaction`。普通内层业务错误的捕获/透传语义不变。
- **Doctor**：`rise doctor --database` 对 PostgreSQL <16 返回失败；支持矩阵为 16 / 18。
- **After Hook**：行为不变；非事务调用下 After 钩子返回错误时 SQL 已执行，请勿直接重试写入，需原子性时在显式事务内调用并透传错误。
- **API 兼容**：v1.7.12 为 1.x 增量兼容版本，无导出符号移除/改名/签名变更。

## [v1.7.11] — 企业级审查整改与 1.x API 冻结（ADR-036）

### Fixed

- **数据库上下文错误映射（P1-01）**：`database` 将 `context.DeadlineExceeded` 映射为 `errs.ErrTimeout`（HTTP 504，保留 cause），`context.Canceled` 保留取消语义（HTTP 499）；事务 `BeginTx`/`Commit`/`SAVEPOINT` 及 `DefaultErrorHandler` 同步统一，修复超时被映射为 500 `internal_error` 的问题。
- **`cache.Remember` panic 隔离（P1-02）**：loader/Store/Codec panic 被 recover 转为 `internal_error` 返回，确保 `done` 关闭与 `rememberFlights` 清理，等待者不再永久挂起、进程不再崩溃。
- **队列优雅停机（P1-04）**：`Worker` 停机后在 `WithShutdownTimeout`（默认 30s）内等待在途任务完成；超时取消任务 ctx 并通过 `FailClaimed`/`Fail` 立即重排，不再依赖 5 分钟租约过期；租约续期在 drain 期间持续生效。
- **指标 `method` 基数（P2-01）**：`Metrics.ObserveHTTP` 将非标准 HTTP 方法统一归并为 `OTHER`，防止任意方法名制造无限 Prometheus 时间序列。
- **异步审计生命周期（P2-02）**：`audit.Middleware` 的异步队列在首次请求绑定当前 `App` 的 `StageFlush` 自动排空；sink/observer panic 被隔离为 `error`，worker 后续事件继续处理；关闭后事件安全丢弃。
- **OIDC 内存状态（P2-03）**：`MemoryStateStore.Save` 清理过期条目并限制进程内最大条目数（4096，超限淘汰最早到期项）。
- **Starter 安全默认（P2-04）**：`/metrics` 仅在配置 `METRICS_TOKEN` 时注册并要求 Bearer 常量时间校验；配置 `RISEGO_AUTH_SECRET`（≥32 字节）自动装配 `middleware.TokenAuth`（可选 `RISEGO_AUTH_AUDIENCE`）；配置 `REDIS_ADDR` 使用 Redis Session 并注册关闭钩子，否则保留内存 Session 并输出生产警告。
- **状态码校验（P2-05）**：`errs.WithStatus` 忽略 `100..599` 之外的值；`Context.Redirect` 仅接受 3xx；`writeErrorEnvelope`/`writeBuffered` 对非法状态码兜底 500；根包 `errInvalid` 统一映射 422。
- **边界校验（P2-06）**：`QueryBuilder.Upsert` 拒绝空数据/空冲突列；`queue.Dispatch` 拒绝 nil backend/job；迁移拒绝非法/重复名称及版本表中不在当前清单的已应用迁移，Rollback/Fresh 执行 Down 前复核 checksum；修正 ORM float 限制文档措辞。

### Changed

- **数据层覆盖率收口**：补充 `database`（QueryBuilder 全条件/聚合/WithRetry/连接观测）、`migrate`（Status/Rollback/Fresh/checksum/锁超时/错误分支）、`orm`（Builder 透传/关联加载/Restore/Cursor 错误）、`queue`（Dispatch/Worker 选项/PostgresBackend 错误分支）回归测试；quality 口径本机实测 database **88.49%**、migrate **85.90%**、orm **89.91%**、queue **86.67%**（四包均 ≥85%，总覆盖率 82.7%），分项基线只升不降。
- **示例烟雾测试**：`examples/plugin-hello` 增加插件注册/中间件/路由测试；`examples/blog-api` 增加迁移金丝雀测试（隔离 schema、`-short` 自动跳过）。
- **API 兼容治理（P1-03）**：新增 ADR-036，记录 v1.7.10 在 1.x 内移除 MySQL/SQLite/Dialect API 为历史兼容例外；自 v1.7.11 起 1.x 严格禁止公开 API 移除/改名/不兼容签名变更。CI API 兼容性门禁恢复对 tag 发布执行（不再跳过 `refs/tags/v*`）。
- **治理配置（P3）**：`.golangci.yml` 启用 `gosec`（测试夹具按规则排除，生产代码逐项处理）；更新 Observable/Queue/Security/Release/Design 文档、Skills 与覆盖率基线。

### Added

- `queue.WithShutdownTimeout(d time.Duration) WorkerOption`：配置队列停机等待在途任务完成的宽限期（默认 30s，`d <= 0` 启动校验返回 `invalid_argument`）。

### 升级说明（v1.7.11）

- **错误映射**：数据库查询超时经 HTTP 返回 504 `timeout` 包络；上下文取消返回 499 空响应（此前数据库路径可能返回 500 `internal_error`）。
- **队列停机**：`queue:work` / Worker 停机等待在途任务最多 30s（默认）；宽限期满取消任务并按 `attempts+1` 立即重试重排（不依赖租约过期）。请确认 Handler 尊重 ctx，否则停机将等待其返回。
- **指标**：自定义/非标准 HTTP 方法统一计入 `method="OTHER"`；依赖原始方法标签的监控/告警需同步调整。
- **审计**：异步审计队列随 App Shutdown `StageFlush` 自动排空，sink/observer panic 被隔离；observer 可能被并发调用，须保证并发安全。
- **OIDC**：`MemoryStateStore` 单实例容量上限 4096，超限淘汰最早到期项；多实例生产请使用共享 `StateStore`。
- **Starter（仅新生成项目）**：`/metrics` 需配置 `METRICS_TOKEN` 才注册；配置 `RISEGO_AUTH_SECRET` 启用 JWT；配置 `REDIS_ADDR` 启用 Redis Session；已有项目请按模板差异同步。
- **边界校验**：`WithStatus` 非法值被忽略；`Redirect` 非 3xx 返回 422；`errInvalid` 统一为 422；`Upsert` 空参数、`Dispatch` nil 返回 `invalid_argument`；迁移重复/空名称返回 `conflict`/`invalid_argument`，未知已应用迁移与回滚 checksum 不一致返回 `conflict`。
- **API 兼容**：v1.7.11 为 1.x 增量兼容版本，唯一新增导出符号为 `queue.WithShutdownTimeout`；v1.7.10 的历史 BREAKING 例外按 ADR-036 记录，后续 breaking 仅允许 `/v2`。

## [v1.7.10] — PostgreSQL 单库收口与 MySQL/SQLite 移除（ADR-035，BREAKING）

### Removed（BREAKING）

- 删除 `database/mysql`、`database/sqlite` 适配器包，移除 `github.com/go-sql-driver/mysql` 与 `modernc.org/sqlite` 依赖及其间接依赖。
- 移除多方言抽象与导出符号：`database.Dialect`（`DialectPostgres/DialectMySQL/DialectSQLite`）、`Dialecter`、`IDInsertExecer`、`ObservedIDInsertExecer`、`SingleConnLocker`、`SQLTx`、`TxStarter`、`QueryExecer`、`NewFromQueryExecer`、`CommandTagFromSQL`、`ResultFromSQL`、`NormalizeDriverValue`；`DB.Dialect/ExecReturningID/ExecReturningIDObserved/Lock`、`Tx.Dialect/ExecReturningID/ExecReturningIDObserved`、`QueryBuilder.WithDialect`、`schema.Builder.WithDialect`。
- `database.QuoteIdent` 签名收敛为 `QuoteIdent(name string) (string, error)`。
- `plugin.Database` 接口移除 `Dialecter` 嵌入、`Lock`、`ExecReturningID`。
- MySQL/SQLite 迁移恢复约定、`GET_LOCK`、SQLite 驱动边界、`?` 占位符/反引号/三种类型映射等方言分支一并移除。

### Changed

- `database`、`schema`、`migrate`、`orm`、`auth/rbac`、`cache/database`、`session/database`、`queue` 全部收敛为 PostgreSQL 单一代码路径（`$n` 占位符、双引号标识符、`RETURNING`、`ON CONFLICT`、JSONB 查询、`pg_try_advisory_lock`）。
- 单元测试改用隔离 schema 的本地 PostgreSQL（`internal/testpg`，默认 `postgres://root:root@localhost:5432/postgres?sslmode=disable`，可用 `RISEGO_TEST_PG_DSN` 覆盖；`-short` 跳过数据库测试）；CI `quality` job 增加 PostgreSQL service，移除 MySQL service 与 MySQL 集成测试。
- `docs/db-dialects.md` 改写为 PostgreSQL 单库契约表；README/01/02/04/05/index/queue-contract/release/security/coverage/llms/skill 文档同步更新；`api-surface.json` 重新生成。
- 新增 `docs/adr/ADR-035-PostgreSQL单库收口与MySQL-SQLite移除.md`。

### Fixed

- ORM 读取 PostgreSQL `uuid` 列：pgx `Values()` 返回的 `[16]byte` 正确映射为 UUID 字符串（此前仅 SQLite TEXT 测试掩盖）。
- `session/database.SaveVersion`：修正 `UPDATE` 语句未使用的 `$3` 参数编号，避免 PostgreSQL `42P18` 错误。

### 升级说明（v1.7.10）

- 仅使用 PostgreSQL 的项目通常无需修改业务代码；如直接引用 `database.Dialect`/`WithDialect`/`QuoteIdent(name, d)` 或非 pgx 后端接口，请按 ADR-035 移除相关调用。
- 使用 `database/mysql` 或 `database/sqlite` 的项目请切回 PostgreSQL 或自行维护驱动适配。
- 本版本包含有意 API 移除；按 ADR-015 兼容门禁，1.x module path 下无法通过放行检查，后续对外主版本发布需升级到 `/v2` module path。
- 运行测试需要本地 PostgreSQL（或设置 `RISEGO_TEST_PG_DSN`）；`go test -short ./...` 会跳过依赖数据库的用例。

## [v1.7.9] — 评审整改与安全加固（ADR-034）

### Fixed

- **校验错误消息**：修复 `validate` 模板参数数量不匹配导致的 `%!(EXTRA string=)` 损坏消息（覆盖 required/min/max/email/url/oneof 等）。
- **生命周期稳定性**：`/readyz` 整体超时/取消后立即返回，健康检查 panic 被隔离为失败项；停机 hook panic 被隔离并汇总为错误，不再崩溃进程。
- **内存缓存锁**：锁续期增加 generation 校验，旧到期回调不会误删已续期锁。
- **Argon2 参数边界**：`crypt.NewHasher` 零值归一化、非法参数不 panic 且 `Hash`/`Verify` 返回 `invalid_argument`，避免大内存分配。
- **Redis 队列 trace**：失败任务归档与 `RetryFailed` 重投保留/恢复 `TraceID`，与 PostgreSQL 一致。
- **cache/database `Set(Forever)`**：修复永久缓存分支在写入成功时仍返回 `internal_error` 的问题（遗漏 error 判空）。
- **数据层默认值**：`database.Open` 默认连接池参数落地为 `MaxConns=20 / MinConns=2 / ConnMaxLifetime=30m`（显式参数优先）。
- **迁移校验**：迁移版本表增加 `checksum` 并校验已应用迁移内容；补齐 MySQL DDL 隐式提交限制与恢复说明。
- **OIDC 安全**：默认拒绝非 HTTPS issuer/端点（显式 `AllowInsecureHTTP: true` 可本地开发）；JWKS 拉取串行化与冷却/负缓存，降低未知 `kid` 外呼放大；增加 token 长度上限与多 `aud` 的 `azp` 校验。
- **API 兼容门禁**：`internal/apisurface` 增加语义签名比对（参数/返回类型/字段/接口/泛型/常量）；签名变化按不兼容拦截，旧无签名基线平滑提示。
- **释放与发布门禁**：Release workflow 先通过复用 CI 的 `verify` job（quality/integration/docs/cross-platform）与复用 `security.yml` 的 `security` job（CodeQL/gitleaks/DAST），`release` needs `[verify, security]` 并执行 `scripts/version-check.sh --release`（要求 CHANGELOG 顶部第一段即当前版本）后才运行 goreleaser；修正 README/observability/performance/security-checklist/coverage/05/db-dialects 漂移；统一环境变量 `RISEGO_DATABASE_DSN`（兼容 `RISEGO_DSN`）。
- **ORM 分页上限**：`Paginate perPage` 与 `CursorPaginate limit` 超过 100 返回 `invalid_argument`；文档 04 与生成 Controller 的 1..100 边界一致。
- **脚手架认证与环境变量**：新增共享 `routes/auth.go requireAuth`，CRUD 路由与 `/admin` 默认未认证返回 401（并避免多 CRUD 重复定义 helper）；starter `.env.example` 改用 canonical `RISEGO_APP_ADDR`（保留旧 `APP_ADDR` 回退）。
- **MySQL 迁移恢复**：补充部分 DDL 失败后幂等重试恢复、checksum 冲突、GET_LOCK 超时与并发迁移集成测试，以及 `docs/04`/`docs/db-dialects.md` 具体恢复核对步骤。
- **能力边界文档**：README/安全清单/英文安全文档明确 JWT 吊销仅回调（多实例需共享吊销源）、MFA 不生成恢复码且 `MemoryReplayGuard` 仅单实例。

### Added

- `database.WithQueryTimeout(d)` 显式查询超时选项（默认关闭）；`database.Options.ConnectRetries` / `ConnectRetryBackoff` 显式启动重试选项（默认关闭）。
- `database.New`/`NewFromQueryExecer` 默认启用有界 OnCommit 执行器（Workers=2、Queue=256，可用 `WithOnCommitConfig` 覆盖）。
- `audit.WithAsyncBuffer(n)` 有界异步队列、`audit.WithPath` 路径脱敏钩子、`audit.WithObserver`（ok/error/dropped）结果回调。
- `oidc.Config.AllowInsecureHTTP` 本地 HTTP OIDC 显式开关（默认 false）。
- `oidc.LoginState`/`NewLoginState`/`StateStore`/`MemoryStateStore`/`AuthCodeURLWithState` 可选 state/nonce 集成辅助；`Callback` 要求非空 codeVerifier/nonce。
- `(*migrate.Runner).WithLockTimeout(d)`；迁移预构建全部迁移后执行；MySQL `GET_LOCK` 等待秒数由 ctx deadline 推导（缺省 30s）。
- `mfa.Config.Strict` 允许 `Skew=0` 仅当前时间步（默认保持 ±1）。
- `scripts/api-baseline.sh` 修正 tag 触发的 API diff 基线（取上一 tag）。
- `auth/oidc` 新增 `FuzzParseClaims`、`internal/upload` 新增 `FuzzValidate` 并纳入 perf workflow Fuzz smoke；MySQL 适配器补充 DSN 归一化与默认池单测。
- `ADR-034` 记录本次整改与兼容性说明。

### 升级说明（v1.7.9）

- **OIDC**：生产必须使用 HTTPS；测试/本地 HTTP mock 需显式设置 `AllowInsecureHTTP: true`。多 `aud` 的 ID Token 必须带匹配的 `azp`；state/nonce 需由业务用 `StateStore` 绑定浏览器会话并单次消费。
- **PostgreSQL 连接池**：默认值从 pgx 隐式默认改为 `20/2/30m`；需要自定义请显式传入 `database.Options`。
- **查询超时/启动重试**：默认不强制超时、不重试；需要时显式配置 `database.WithQueryTimeout` 或 `Options.ConnectRetries`/`ConnectRetryBackoff`。
- **OnCommit**：默认启用有界执行器（2 worker/256 队列），队列满丢弃并记日志；关键持久事件仍应使用 `queue.DispatchTx`。
- **RBAC**：`NewStoreWithCache` 仅限单实例且共用同一 Store；多实例必须使用实时查库的 `NewStore`。
- **Redis 队列**：失败归档与重投保留 `TraceID`；历史数据无 trace 时为空串。
- **迁移**：已应用迁移内容与记录的 checksum 不一致时返回 `conflict`；锁等待超时返回 `timeout`。
- **脚手架/安全**：生成 CRUD 路由默认要求认证（未认证 401）、分页 `per_page` clamp 1..100；starter 监听地址优先 `RISEGO_APP_ADDR`（兼容 `APP_ADDR`）；`doctor --config` 输出明确仅语法/存在性校验。
- **MFA**：`Config.Strict=true` 时 `Skew=0` 严格仅当前时间步；默认行为不变。
- **ORM 分页**：直接调用 `Paginate(page, perPage)` 或 `CursorPaginate(ctx, cursor, limit)` 时 `perPage`/`limit` 超过 100 将返回 `invalid_argument`；生成 Controller 已 clamp HTTP `per_page` 到 1..100。
- **脚手架**：`/admin` 与生成 CRUD 共用 `routes/auth.go requireAuth`，默认未认证 401；接入认证中间件并写入 `c.User()` 后可访问；`.env.example` 使用 `RISEGO_APP_ADDR`。
- **发布**：tag 触发的 Release 在 `verify`（CI）与 `security`（CodeQL/gitleaks/DAST）均通过后执行 `version-check.sh --release`；未完成 GitHub 环境审批/tag 保护配置前不得视为已发布验证。

## [v1.7.8] — CI 修复：Cosign bundle 签名与 GolangCI 告警清零

### Fixed

- **发布签名（Release workflow）**：Cosign 新版要求 bundle 输出格式；`signs` 改为
  `signature: "${artifact}.sigstore.json"` + `cosign sign-blob --bundle=${signature} ${artifact} --yes`，
  移除已弃用的 `--output-signature`/`--output-certificate`；发布校验命令同步为
  `cosign verify-blob --bundle checksums.txt.sigstore.json ... checksums.txt`。
- **GolangCI（errcheck/staticcheck）**：OIDC HTTP 响应体关闭显式处理错误；配置测试 `os.Unsetenv`
  检查返回值；EC JWK 公钥解析改用 Go 1.27 推荐的 `ecdsa.ParseUncompressedPublicKey`（移除已弃用
  `elliptic.Curve.IsOnCurve` 与 `PublicKey.X/Y` 直接构造）；测试改用 `rsaKey.N/E` 与
  `PublicKey.Bytes()`；CSRF 校验读取嵌入 `context.Context` 的 `c.Value`。
- **版本治理**：v1.7.7 标签已发布且 Release 因签名失败未产出正式产物；按“已发布标签不移动”规则保持
  v1.7.7 标签不变，发布 **v1.7.8** 修复版本（版本常量/README/docs/release-checklist 同步）。

### 升级说明（v1.7.8）

- 行为/API 无变化，仅修复 CI 与签名配置；请使用 v1.7.8 产物替代 v1.7.7（v1.7.7 未完成签名发布）。
- 校验签名使用 `checksums.txt.sigstore.json` bundle（不再生成 `.pem`/`.sig` 分离文件）。

## [v1.7.7] — 企业级加固：阻断缺陷清零、数据层/体验修复与阶段 2 能力（ADR-031/032/033）

### Added

- **HTTP 直写入口（P2-10）**：新增 `(*Context).ServeHTTP(h http.Handler)`——先复制缓冲 Header 并标记 committed，再直写底层 ResponseWriter；首次写出的状态码同步到 `Response` 供 AccessLog/Metrics/Trace 读取，HEAD 丢弃 body，支持缓冲 Header（如安全头）保留；`middleware.WrapHTTP` 复用该路径，不再绕过缓冲 Header 或重复写出；starter 的 `/metrics` 路由改用该入口。
- **脚手架配置接线**：`DatabaseConfig` 新增 `max_conns`/`min_conns`（传递到 `database.Options`）；配置 DSN 时自动 `WithDB(db)`（启用 `/healthz`、`/readyz`）并注册 `StageClose` 关闭数据库。
- **发布治理**：新增 ADR-031/032/033；`cmd/rise/version_test.go` 校验 CHANGELOG 顶部、git 标签与 README `go install` 版本；CI 新增文档 strict 构建 job、跨平台 job（macOS 单测/Windows 构建）、security job（CodeQL/gitleaks/DAST 基线）与 perf 夜间 workflow；`scripts/version-check.sh`/`release-check.sh`/`upgrade-check.sh`/`dast-baseline.sh`。
- **供应链治理**：Tag 触发 `release.yml`（goreleaser + Syft SBOM + Cosign keyless 签名）；Actions 全部固定提交 SHA；`govulncheck` 通过 `go.mod tool` 可复现；移除 testcontainers 自动容器依赖（集成测试统一 `RISEGO_TEST_*` 环境变量）；新增 dependabot 与治理文件（CONTRIBUTING/CODEOWNERS/SUPPORT/Issue/PR 模板）。
- **可观测性与运维（阶段2）**：`middleware.Trace` 提取 W3C `traceparent`；`queue.Worker` 新增 `WithLagMetrics`（可选周期 Lag 采集）；CLI 新增 `queue:failed`/`queue:retry`；starter `/metrics` 支持 `METRICS_TOKEN` Bearer 鉴权；新增 `audit` 审计日志包；OTel metrics 决策见 ADR-033。
- **企业安全与 API 能力（阶段2）**：新增 `auth/oidc`（授权码+PKCE/JWKS/RS·ES 校验）、`auth/mfa`（RFC 6238 TOTP + 重放防护）、`openapi`（显式元数据 OpenAPI 3.1 生成/Schema 反射）；新增 ADR-032/033、英文核心文档扩展；`metrics.ObserveDBQueryWithSlowThreshold`。

### Fixed

- **全局中间件错误观测（P1-01）**：中间件链在每一层（全局/分组/路由/handler）完成后映射错误；全局 RateLimit/CSRF/Session 等提前返回的错误在交给外层观测中间件前已完成缓冲响应映射，AccessLog/Metrics/Trace 记录最终状态码（429/403/500 等）。
- **CSRF 跳过条件（P1-05）**：CSRF 改为检查 `TokenAuth` 验证成功后写入的私有 context 标记，不再读取公开可写的 `ctx.User()`；会话/业务中间件调用 `SetUser` 不再误绕过 CSRF。
- **嵌套事务 panic（P1-02）**：`Tx.Transaction` 在 panic 路径执行 `ROLLBACK TO SAVEPOINT`/`RELEASE SAVEPOINT` 并丢弃本层 OnCommit 回调后再重抛；外层 `recover` 后提交不再包含内层写入。
- **SQLite/MySQL 事务错误分类（P1-03）**：`sqlTxer`/`mysqlTxer` 的 Query/Exec/ExecReturningID 统一经 `classifyErr`，事务内唯一冲突/死锁映射 `db.unique_violation`/`db.deadlock`。
- **非 pgx 后端健康检查与关闭（P1-04）**：SQLite/MySQL 适配器实现 `Ping`/`Close`；`DB.Ping` 在 `pool == nil` 时调用适配器 Ping（不支持后端返回明确错误，不再恒 nil）；`DB.Close` 透传关闭适配器连接池。
- **Redis 锁 TTL 校验（P1-06）**：`AcquireLock`/`ExtendLock` 拒绝非正或子毫秒 TTL，返回 `invalid_argument`，防止永不过期锁或误删锁却报告续期成功。
- **内存缓存并发安全（P1-07）**：`Get`/`Exists` 在锁内完成过期判断与值拷贝；`Incr`/`Expire` 以新条目替换而非就地修改共享对象，消除并发数据竞争。
- **PostgreSQL 队列空队列 Lag（P1-09）**：Lag SQL 增加 `COALESCE(..., 0)`，空闲队列返回 0 而非扫描 NULL 报错。
- **脚手架配置错误与生成物（P1-08/P2-09）**：starter `bootstrap.New` 不再静默吞配置错误（解析失败/未知字段返回 error）；`database.yaml` 的 DSN 改为可选（未配置则以无数据库模式启动）；CRUD 生成控制器 `Destroy` 成功返回 204 `NoContent`；修正 starter 配置/路由模板过时注释。
- **发布文档**：版本同步至 v1.7.7；`SECURITY.md` 移除占位邮箱并更新支持版本策略；修正 `docs/04` 的 UUID ORM 选项名漂移（`orm.WithUUIDPK[T]()`）。
- **ORM/数据层 P2（P2-01/02/03/04/05/06/08）**：`UpdateByID/UpdateByIDs` 拒绝主键/软删除/自动时间戳列并固定 SET 列序；模型缺默认时间戳/软删除字段时关闭对应能力、覆盖缺字段构造期报错；关联加载非法字段返回 `invalid_argument`；`InsertAll` 预校验空行/行键一致；`wrapDB` 透传所有 `*errs.Error`，`First/Value` 与 `DB/Tx.Query/Exec` 统一错误模型；`InsertGetID` 走 TxGuard 与观测；表单绑定按字段位宽解析并校验溢出。
- **慢查询阈值与队列/Session（P2-12）**：慢 SQL 指标按实际配置阈值统计；`rise_failed_jobs` 增量列保存并恢复 `max_attempts/priority/trace_id`，`FailedJob` 增加 `TraceID`，PG `RetryFailed` 单事务原子重投；Session 数据变更冲突默认返回明确 `409 conflict`（`IgnoreSaveConflict` 可降级），新增 `Session.DataChanged()`。
- **P3 体验项**：`WithRetry(attempts<1)` 返回 `invalid_argument`；`QueryBuilder.NoLimit` 清空分页状态、UUID 游标校验字段；`Context` 支持有界 multipart 表单绑定与 CSRF `_csrf` 字段；`view` Globals 合并保留 json/db 标签别名；starter 观测中间件位于 Recover 外侧（panic 仍记录 500）并提示内存 Session 仅单实例；SMTP 拒绝 CR/LF 头注入并包装 Quit 错误；`QueryInt/ParamInt64` 与 `schedule At` 严格整数解析；`Shutdown` 保证关闭注入监听器；补直写响应交互文档。
- **P2-07 更正**：复核确认基线 `RateLimitKey` 已有参数校验（原报告误报），补回归测试锁定。

### 升级说明（v1.7.7）

- **观测**：全局中间件短路错误（429/403/401/5xx）现在以最终映射状态码进入 AccessLog/Metrics/Trace（此前可能记为 200）；依赖旧行为的仪表盘/告警需同步。
- **CSRF**：仅 `TokenAuth` 验证通过的请求跳过 CSRF；自定义会话中间件调用 `ctx.SetUser` 不再跳过（修复预期）。
- **缓存**：Redis `AcquireLock`/`ExtendLock` 的 TTL 必须 ≥1ms 且 >0，非法参数返回 `invalid_argument`。
- **数据层**：非 pgx 后端 `DB.Ping` 实际执行适配器 Ping，不支持的后端返回 `internal_error`（此前恒 nil）；`DB.Close` 会关闭 SQLite/MySQL 连接池；SQLite/MySQL 事务内唯一冲突/死锁映射规范 `db.*` 错误；嵌套事务 panic 会回滚内层并丢弃该层回调。
- **脚手架**：`config/database.yaml` 解析失败或未知字段会阻止启动；DSN 未配置时以无数据库模式启动；新增 `max_conns`/`min_conns` 支持；`/metrics` 直写保留安全头，生产环境建议置于内网或加鉴权；生成 CRUD `DELETE` 成功响应由 200 空体变为 204。
- **ORM**：更新主键/软删除/created_at/updated_at 等自动维护列返回 `invalid_argument`；缺默认时间戳/软删除字段的模型不再生成对应列 SQL。
- **Session**：数据变更 + 版本冲突重试耗尽默认返回 `conflict`（409）；需要旧降级行为显式设置 `session.Config{IgnoreSaveConflict: true}`。
- **队列**：升级后先执行 `queue.EnsureTables` 为 `rise_failed_jobs` 增量补列；`RetryFailed` 恢复元数据。
- **输入/CSRF**：`QueryInt/ParamInt64`、`schedule At` 拒绝尾随杂质；multipart 表单可用于 `Bind`/`Post` 与 `_csrf`。
- **starter**：`/metrics` 配置 `METRICS_TOKEN` 时需 Bearer 令牌；中间件顺序调整（panic 仍产生 500 观测）；默认内存 Session 仅建议开发/单实例。
- **供应链/CI**：集成测试不再自动启动容器（需 `RISEGO_TEST_*` 环境变量）；Actions 固定 SHA；`govulncheck` 改为 `go tool govulncheck`。
- **兼容性**：无导出符号移除/改名；新增 `(*Context).ServeHTTP`、`audit`、`auth/oidc`、`auth/mfa`、`openapi`、`FailedJob.TraceID`、`Session.DataChanged`、`session.Config.IgnoreSaveConflict`、`queue.WithLagMetrics`、`metrics.ObserveDBQueryWithSlowThreshold` 等已登记 `api-surface.json`（ADR-031/032/033）。

## [v1.7.5] — 生命周期、ORM/DB 边界与工程化（ADR-030）

### Added

- **生命周期（App）**：新增 `WithListener(net.Listener)` 与 `RunContext(ctx) error`；`Run()` 复用内部实现并保留 SIGINT/SIGTERM 处理；停机总预算从停机开始统一计时（覆盖 HTTP Server 排空与阶段/hook），移除信号路径 15s 硬编码；`errorsJoin` 改用 `errors.Join`。
- **ORM/DB 观测边界**：新增 `database.ObservedExecutor`、`database.ObservedIDInsertExecer` 与 `(*DB)/(*Tx).QueryObserved/ExecObserved/ExecReturningIDObserved`、`(*database.DB).PoolStats()`；ORM `Builder.Get/First/cursorQuery`、写路径及 MySQL/SQLite Create（LastInsertId）统一经观测入口（DB 指标 + 慢 SQL 日志 + Tx guard）。
- **跨方言错误映射**：SQLite/MySQL 适配器将唯一冲突映射为 `errs.ErrUniqueViolation`、死锁/锁等待/忙映射为 `errs.ErrDeadlock`；`wrapDB` 透传规范 `db.*` 错误；`WithRetry`/`isSerializationFailure` 识别规范错误。
- **适配器配置**：`sqlite.Config`/`OpenWithConfig`（默认单连接、`busy_timeout=5s`、`foreign_keys=ON`、WAL、Ping）；`mysql.Config`/`OpenWithConfig`（默认 `MaxOpenConns=25`/`MaxIdleConns=10`/`ConnMaxLifetime=5m`/`ConnMaxIdleTime=2m`，移除硬编码 20）；两者实现 `PoolStats`。
- **metrics 周期采集器**：`metrics.CollectorConfig`、`NewCollector`、`(*Collector).Run/CollectOnce`（DB 池 used/idle/max + 队列 Lag，显式启动、随 ctx 停止、无全局 goroutine）。
- **工程化**：`bootstrap.New()` 返回 `(*risego.App, *database.DB, error)`；starter 模板默认接线 `BodyLimit/Metrics/Trace/RateLimit/CORS/Session/CSRF` 与 `/metrics` 端点；`migrate:status` 经 `cmd.OutOrStdout()` 输出；上传校验/落盘内部逻辑拆分至 `internal/upload`（公开 API 不变）。

### Changed

- **config 严格解析**：`Load` 使用 `yaml.Decoder.KnownFields(true)` 拒绝未知字段；env 覆盖递归嵌套结构（`PREFIX_<NAME>_<OUTER>_<INNER>`）并支持 `time.Duration`；整数/浮点数使用 `strconv` 严格解析（拒绝尾随垃圾）。
- 文档明确 `auth.SetCanFunc` 与插件包级全局注册表计划 v2.0 移除，新代码使用实例级 `auth.Policy` 与显式注入。

### 升级说明（v1.7.5）

- **config.Load**：YAML 中未知字段（拼写错误/未声明键）从静默忽略变为返回 `invalid_argument`；环境变量新增嵌套覆盖与 `time.Duration` 解析；数字环境变量拒绝 `12abc` 这类尾随垃圾。
- **SQLite 适配器**：默认 `MaxOpenConns=1`、`busy_timeout=5000`、`foreign_keys=ON`、WAL，并在 `Open` 时 Ping；需要并发读连接可显式使用 `sqlite.OpenWithConfig`。
- **MySQL 适配器**：默认连接池由硬编码 20 调整为 25（MaxIdle 10、生命周期 5m、空闲 2m），可用 `mysql.OpenWithConfig` 覆盖。
- **错误映射**：SQLite/MySQL 唯一约束冲突现在返回 `db.unique_violation`（409），锁/死锁返回 `db.deadlock`（409），不再落入 `internal_error`。
- **HTTP 停机**：`Run()` 信号停机遵循 `ShutdownConfig` 总预算（默认 60s，含 HTTP 排空）；注入 `WithListener` 的监听器由 `RunContext/Shutdown` 关闭。
- **脚手架**：新生成项目的 `bootstrap.New` 签名变为三返回值；默认启用安全中间件与 `/metrics`。已有项目升级时可按模板同步（旧 `New()` 两返回值调用需调整）。
- 兼容：无导出符号移除/改名；新增 21 个导出符号已登记 `api-surface.json`。

## [v1.7.4] — 性能、可观测性与错误映射统一（ADR-029）

### Added

- **`database.WithSlowQueryThreshold`（P-05）**：自定义慢查询告警阈值（默认 200ms）；`QueryBuilder.observe` 超阈值输出结构化 Warn 日志（`table`/`op`/`duration_ms`/占位 SQL，不含绑定参数值），并继续上报指标。
- **测试**：validate `-race` 并发校验；路由 404/405 固定标签与中间件链顺序；内存限流分片并发/过期/容量；Redis 限流单 hash 状态；Count+Join/Alias、写语句列排序、InsertAll 宽表动态分块、WhereIn 上限、慢查询日志；Redis promote 批量与 failed 截断；调度 panic 恢复/同任务防重入；Session LastSeen 节流与 Cookie 去重、Redis 版本键 TTL/原子 LoadVersion；AccessLog/Metrics 映射状态与 inflight panic、Recover ErrAbortHandler、canceled 499、Content-Length。

### Changed

- **P-01**：移除 `validate` 包级互斥锁，校验并发执行。
- **P-02/P-03**：`Routes` 构建期预编译全局+路由中间件链与 405 匹配索引（段数+首段字面量）；404/405 的 `RoutePattern` 固定为 `unmatched`/`method_not_allowed`（不再把原始路径写入 Metrics/Trace 标签）。
- **P-04**：内存限流器 64 分片（每片独立锁/清扫/容量）；Redis 限流改单 hash 令牌桶（内存与脚本 O(1)）。
- **P-05**：`Count` 支持 Alias/Join；`Insert`/`InsertGetID`/`Update` 列序稳定排序；`InsertAll` 按方言参数上限/列数动态分块（单块 ≤500 行）；`WhereIn` 参数上限 5000；ORM 缓存列→字段映射计划。
- **P-06**：PG `RequeueExpired` 单条数据修改 CTE；Worker 空轮询指数退避（封顶 5s）；Redis `promoteLua` 每批 200 且 `RequeueExpired` 循环清空积压；Redis failed 列表 `LTRIM` 保留最新 10000 条；调度任务 panic 恢复并记录错误，同实例同任务防并发重入。
- **P-07**：`DefaultEncoder` 固定 struct 序列化；非流式缓冲响应写 `Content-Length`；`Context` 缓存 URL query；Redis Session 版本键同步 TTL、`LoadVersion` 单 Lua 原子读取；Session LastSeen 按 60s 节流、`Set-Cookie` 仅新建/Regenerate 下发。

### Fixed

- **错误映射前移**：最内层映射 handler 错误到缓冲响应，外层 `AccessLog`/`Metrics`/`Trace` 读取最终状态码并保留 `error_code`；`DefaultErrorHandler` 对 `context.Canceled` 写入 499 空响应，AccessLog 记 Info；`Metrics` inflight 使用 `defer`；`Recover` 栈缓冲扩至 64KB、`http.ErrAbortHandler` 重新 panic、流式已 commit 不写缓冲。

### 升级说明（v1.7.4）

- 404/405 的 `RoutePattern()` 标签变为固定值 `unmatched` / `method_not_allowed`；依赖原路径/`"/"` 标签的监控面板需同步。
- `AccessLog`/`Metrics` 对错误请求记录最终映射状态码（此前部分路径记为 200）；`context.Canceled` 返回 499 空响应。
- Redis 限流由滑动窗口改为令牌桶（平滑限速、单 hash O(1) 状态）；同窗口内突发行为略有差异。
- `WhereIn`/`WhereNotIn` 超过 5000 参数返回 `invalid_argument`；`InsertAll` 宽表按参数上限分块；慢查询默认 200ms 输出 Warn 日志（含占位 SQL，不含参数值）。
- Session 纯读取请求不再写存储与重发 `Set-Cookie`；`LastSeen` 最多延迟 60s 更新（`IdleTimeout` 需大于该节流粒度）。
- Redis 失败任务列表仅保留最新 10000 条；调度长任务执行期间后续 tick 记 Skipped。
- 兼容：无导出符号移除/改名；新增 `database.WithSlowQueryThreshold` 已登记 `api-surface.json`。

## [v1.7.3] — 安全基线：传输/认证/输入加固（ADR-028）

### Added

- **ServerConfig / WithServerConfig（S-01）**：`ReadHeaderTimeout`（默认 10s）、`ReadTimeout`（30s）、`WriteTimeout`（默认 0 兼容流式）、`IdleTimeout`（60s）、`MaxHeaderBytes`（1MB）；负值关闭对应超时；`http.Server.ErrorLog` 桥接 `slog`。
- **安全头与 CORS（S-01）**：`SecurityHeadersOptions` 新增 `FrameOptions`/`HSTS`/`PermissionsPolicy`（默认安全值，字段 `"-"` 禁用），`CSP` 默认 `default-src 'self'`；`CORS` 的 `AllowHeaders` 白名单过滤生效、新增 `CORSOptions.ExposeHeaders`。
- **`LoginRateLimitDual`（S-02）**：叠加「纯 IP」与「IP+账号」两层限流，阻止变换用户名绕过单 IP 上限。
- **JWT 加固（S-02）**：`Claims` 新增 `NotBefore`(nbf)/`ID`(jti)/`Extra` 自定义声明；`TokenIssuer` 默认 30s leeway、16KB 长度上限、`Parse` 校验 nbf/长度/吊销回调；`NewRS256` 校验密钥 ≥2048 位；新增 `TokenOption`（`WithTokenLeeway`/`WithMaxTokenLength`/`WithKeyID`/`WithVerificationKey`/`WithRevocationCheck`）、`NewHS256WithOptions`/`NewRS256WithOptions`、`IssueWithClaims`。
- **`Session.Config.AllowInsecure`（S-03）**：非 `__Host-` Cookie 关闭 Secure 必须显式声明。
- **`Context.BodyError()`（S-04/F-07）**：暴露 `Post` 等读取器的 JSON/表单解析错误。
- **测试**：ServerConfig/安全头/CORS；JWT nbf/leeway/长度/RSA 位数/kid 轮换/jti 吊销/Extra；Argon2 版本与参数边界；双层限流；CSRF 已验证 Bearer 与 JSON 仅头；Session AllowInsecure/readyz 并行脱敏；上传危险扩展/嗅探/权限；Redirect 反斜杠；static os.Root/Cache-Control；SMTP STARTTLS 强制；form tag 选项；View 状态保留；body 缓存。

### Fixed

- **S-01**：`http.Server` 补齐超时/请求头上限/ErrorLog；安全头默认下发 HSTS、Permissions-Policy、CSP；CORS 使用 `AllowHeaders` 白名单并支持 `Expose-Headers`。
- **S-02**：`TokenIssuer.Parse` 增加 nbf/leeway/长度/kid/吊销校验；`crypt.Hasher.Verify` 校验 argon2 版本、`m ≤ 1GiB`、`t ≤ 10`、`p ≤ 16` 与盐/哈希长度。
- **S-03**：CSRF 仅对 `ctx.User()!=nil`（TokenAuth 已验证）跳过；JSON 请求不再读取 body 中的 `_csrf`；`readyz` 并行检查（整体 1s）且失败响应仅返回 `status=unavailable` 与失败项名称，底层错误写日志；`Regenerate` 旧 ID 在新会话保存成功后才销毁。
- **S-04 / F-07**：`UploadedFile.Save` 默认拒绝危险扩展名与嗅探不符、目录 `0700` 文件 `0600` `O_EXCL`；`Redirect` 拒绝任何含 `\` 目标；`static` 改用 `os.Root` 并设置 `Cache-Control: public, max-age=3600`；`SMTPConfig.RequireTLS`（nil=true）默认强制 STARTTLS；表单绑定剥离 tag 选项（`,omitempty`）；`Context.View` 保留既有状态码；`Context` 缓存请求体，`Post` 后 `Bind` 不再 EOF。

### 升级说明（v1.7.3）

- **CSRF**：仅经 `middleware.TokenAuth` 验证通过（`ctx.User()!=nil`）的请求跳过；仅带 `Authorization: Bearer` 前缀不再跳过。JSON 请求只接受 `X-Csrf-Token` 请求头，表单字段 `_csrf` 仍可用于非 JSON 表单。
- **Session**：非 `__Host-` Cookie 名称且 `Secure=false` 必须显式设置 `AllowInsecure: true`（仅本地 HTTP 开发），否则启动配置校验失败。
- **SMTP**：`SMTPConfig.RequireTLS` 为 nil 时默认 true——非隐式 TLS 且服务器不宣告 STARTTLS 将返回 `mail.unavailable` 错误，不再明文降级；兼容旧行为请显式设为 false。
- **上传**：默认拒绝可执行/可渲染扩展名（`.html/.htm/.svg/.js/.php/.sh` 等）与内容嗅探/MIME 不符；文件权限 0600、目录 0700。
- **静态资源**：改为 `os.Root` 限定访问并新增 `Cache-Control: public, max-age=3600`。
- **安全头**：`middleware.SecurityHeaders()` 默认下发 CSP(`default-src 'self'`)、HSTS、Permissions-Policy；需要旧行为可用选项字段 `"-"` 关闭。
- **readyz**：失败响应不再包含底层错误文本，仅 `data: {status:"unavailable", failed:[...]}`；检查并行执行。
- **兼容**：无导出符号移除/改名；新增 15 个导出符号已登记 `api-surface.json`。

## [v1.7.2] — 正确性修复、请求体上限与游标查询扩展（ADR-027）

### Added

- **`database.QueryBuilder.Clone` / `ResetOrderBy`（F-03）**：导出独立副本（深拷贝条件、`cond.vals`、Join、选列、排序）与排序重置方法，供 ORM 游标分页保留调用方过滤条件且不污染原 Builder。
- **Redis 全局任务 ID（F-02）**：`rise:jobs:seq` 计数器在 `enqueueLua` 内 `INCR` 分配任务 ID（多实例/重启唯一）；首次使用从旧 data/failed 数字 ID 校准；`RetryFailed` 复用旧 ID 后推进 seq 下界；unique 冲突不消耗序号；文件头键布局与 `docs/queue-contract.md` 同步。
- **测试**：SQLite `Fresh` 单测、PG/MySQL `Fresh` 集成；Redis miniredis 多实例 ID / unique 不耗号 / RetryFailed 推进 / 旧 ID 校准与真实 Redis 多实例集成；ORM 游标过滤（SQLite int64/UUID、PG/MySQL 集成、fakeExec SQL）；PG 真库 JSON Contains/KeyExists/WhereRaw 字面量 `?`、SQLite WhereRaw 字面量 `?`；Session 冲突合并/409 状态/Regenerate 失败保护；中间件成功响应不被会话冲突覆盖；根包 JSON/表单/multipart/默认 8MB/BodyLimit 413 用例。

### Fixed

- **F-01 `migrate.Fresh` 重入迁移锁**：抽取 `migrateLocked`，`Fresh` 单次 `withLock` 内完成回滚与重跑，不再调用公开 `Migrate` 导致 PG advisory lock / MySQL `GET_LOCK` 自等待超时。
- **F-03 `CursorPaginate` 丢弃过滤条件**：基于 `b.qb.Clone()` 保留调用方 `Where/WhereIn/Join/Field` 与软删/Unscoped 状态，再追加游标条件与 keyset 排序；原 Builder 不被修改。
- **F-04 占位符构建期化与 JSONB 条件**：`renderCond` 阶段按方言直接输出 `$n`/`?`，取消执行期 `toSQL` 全串改写；`WhereRaw` 跳过引号/注释/dollar-quoted 内 `?` 并校验占位符数量与绑定参数一致；PG `WhereJSONKeyExists` 改用 `jsonb_exists(col, $n)`；同源修复 `WhereOrLike` 参数缺失与 `DropNullCond` 方言引号匹配。更新 `database/jsonb_test.go` 中固化错误 SQL 的断言。
- **F-06 Session CAS 冲突**：内置 memory/redis/database 冲突错误统一 409；仅 `LastSeen` 续期冲突忽略，业务修改冲突重读合并后有限重试；`middleware.Session` 在 handler 已成功时不再被冲突覆盖为 409；`Regenerate` 旧 ID 在新会话保存成功后再销毁。
- **F-05 请求体/上传总大小限制（核心）**：`runRoute` 对带 body 请求统一包裹 `http.MaxBytesReader`（`WithMaxUpload`，默认 8MB，覆盖 JSON/表单/multipart）；`Context.Bind`/`File` 对超限统一返回 413 `payload_too_large`，不再被包成 422；`parseForm` 透传解析错误。

### 升级说明（v1.7.2）

- **默认请求体上限**：未显式配置 `WithMaxUpload` 时，所有带 body 请求（含 JSON/表单/multipart）默认上限 8MB，超限返回 413；此前仅 `File()` 将其用作内存阈值。需要更大请求体的接口请显式 `WithMaxUpload(n)`。
- **`WhereJSONKeyExists` SQL 形态变化**：PG 下由 `col ? key` 改为等价的 `jsonb_exists(col, key)`（解决 `?` 与占位符冲突）。
- **`WhereRaw` 收紧**：占位符（引号外 `?`）数量必须等于绑定参数数量，不匹配返回 `invalid_argument`；字符串/注释/`$$...$$` 内的 `?` 作为字面量保留。原生片段中的 JSONB `?` 运算符请改用 `jsonb_exists`。
- **`CursorPaginate` 行为**：保留 Builder 既有过滤/Join/选列与软删状态；调用方自定义 `OrderBy` 由 keyset 排序接管。
- **Session 并发语义**：同一会话并发保存改为重读合并重试（不同键不丢更新，同键后写者生效），显式持续冲突返回 409；仅 LastSeen 续期冲突忽略；handler 成功不再被会话保存冲突覆盖为错误响应；`Regenerate` 保存失败时旧会话仍可用。
- **兼容**：无导出符号移除/改名；新增 `QueryBuilder.Clone` / `ResetOrderBy` 已登记 `api-surface.json`。

## [v1.7.1] — 查询接口去 pgx（BREAKING）与剩余审计项闭环（ADR-026）

### Added

- **真实 Redis 集成门禁（AUD-03）**：新增 `queue/driver/redisbackend/redis_integration_test.go`
  （`integration` tag，`RISEGO_TEST_REDIS_ADDR`；未配置自动跳过；随机前缀 + SCAN 清理）：
  真实 Redis 全链路、Fencing/过期 attempts、并发 Claim/Complete 不丢不重、并发 Fail 与
  RetryFailed 失败归档不丢失。
- **CI**：`integration` job 增加 `redis:7-alpine` service，注入 `RISEGO_TEST_REDIS_ADDR=127.0.0.1:6379`
  至 DSN 断言、PG 集成、race 与覆盖率步骤。
- **`database.ResultFromSQL` / `database.WrapError`**：统一 `database/sql` 结果合成与
  错误标准化出口（供 SQLite/MySQL 适配器与 ORM 复用，不暴露 pgx）。
- **自动 OnCommit 排空（AUD-15）**：`App.Shutdown` 在 StageQueue 与 StageFlush 之间自动调用
  实现 `WaitOnCommit(context.Context) error` 的 WithDB 句柄（`*database.DB`），使用剩余总预算；
  `DB.Close` 在启用有界执行器时先以 5s 宽限期排空回调再关闭连接池。

### Changed — BREAKING（ADR-026，需人工迁移）

- **公开查询接口去 pgx（AUD-14）**：
  - `database.SQLTx`、`database.QueryExecer`、`database.Executor`、
    `(*database.DB).Query/Exec`、`(*database.Tx).Query/Exec` 返回值改为
    `database.Rows` / `database.Result`，不再出现 `pgx.Rows` / `pgconn.CommandTag`。
  - `database.CommandTagFromSQL` 返回 `(Result, error)`（保留符号名；请使用 `ResultFromSQL`）。
  - `database.AdaptRows(v any) Rows` / `database.AdaptResult(v any) Result` 参数改为 `any`
    （内部兼容 `Rows`/`pgx.Rows` 与 `Result`/`pgconn.CommandTag`，旧调用源码仍可编译）。
  - `database/sqlite` 与 `database/mysql` 适配器直接实现 `database.Rows`/`Result`，删除
    `pgx`/`pgconn`/`pgtype` 导入与 pgx 模拟方法；`database` 内部经 `pgxSessionAdapter`
    适配 PG 池/事务。
  - `orm` 移除 `pgx`/`pgconn`/`pgtype` 直接依赖：`wrapDB` 委托 `database.WrapError`，
    行映射改用 `sql.Scanner` 通用路径，查询路径消费 `database.Rows`。
  - **保留**：`Open/New/Options.AfterConnect/DB.Pool/DB.Acquire/TxOption/Isolation`
    作为显式 PostgreSQL 驱动入口；`database/decimal` PG codec 扩展保留 pgx。
- **Plugin 注册状态生命周期（AUD-17）**：`pluginApps` 改为
  `map[weak.Pointer[risego.App]]struct{}` 并通过 `runtime.AddCleanup` 在 App 回收后清理表项
  （不阻止 App GC；`Register` 单次调用契约不变）。
- **config:check 输出明确化（AUD-21）**：`Short`/`Long` 明确环境变量/密钥强度 + YAML
  语法/存在性（可选类型化 Schema）；成功输出区分无 ConfigDir / 无 Schema / N 个 Schema。

### Fixed

- 清理 `database/sqlite`、`database/mysql` 注释中的旧 pgx 适配描述。
- 文档同步：`docs/04` 查询接口契约、`docs/02` 停机顺序与 `config:check` 说明。

### 升级说明（v1.7.1 — 含受控 BREAKING）

- **BREAKING（ADR-026，遵循 ADR-015 例外流程）**：查询接口返回类型变更。自定义
  `QueryExecer`/`Executor`/`SQLTx` 实现与使用 `DB.Query/Exec`、`Tx.Query/Exec` 的代码：
  - 行集读取改用 `Rows` 的 `Next/Scan/Err/Close/Columns/Values`；过渡期可用
    `database.AdaptRows(v)` 包装已有 `pgx.Rows`。
  - 执行结果改用 `Result.RowsAffected()`；`CommandTagFromSQL`（或新名 `ResultFromSQL`）
    返回值已改为 `Result`。
  - 导出符号名未移除（`api-surface -diff` 移除 0）；签名变化不在机检范围，按 ADR-026
    与本节人工迁移。
- **行为变化**：`App.Shutdown` 自动等待 WithDB 的 OnCommit 排空（超时计入错误汇总但不阻断
  StageFlush/StageClose）；`DB.Close` 在配置 `WithOnCommitConfig` 时最多额外等待 5s；
  `config:check` 成功输出文案变化（脚本如匹配旧字符串需更新）。
- **兼容**：`plugin.Register` 单次调用语义、`ShutdownConfig` 默认预算与 OnCommit 有界池
  可选语义不变；`AdaptRows/AdaptResult` 旧调用方式继续编译。

## [v1.7.0] — 架构加固与观测边界（ADR-025）

### Added

- **Auth 实例级策略（AUD-09）**：新增 `auth.Policy` / `auth.PolicyFunc` / `auth.DefaultPolicy()` 与
  `middleware.RequirePermissionWithPolicy(policy, action)`；`SetCanFunc` 保留但 Deprecated
  并改为 RWMutex 并发安全（nil 恢复默认）。
- **Database 内部适配层（AUD-14）**：新增 `database.Rows` / `database.Result` 最小接口与
  `AdaptRows` / `AdaptResult`；database 内部 collect 与 orm mapRows/cursor 迁移至适配层，
  公开 `Executor`/`SQLTx`/`QueryExecer` 签名保持至 v2.0。
- **Shutdown 预算与 OnCommit 有界执行器（AUD-15）**：新增 `risego.ShutdownConfig` 与
  `WithShutdownConfig`（总预算默认 60s、阶段/hook 超时）；新增
  `database.OnCommitConfig`、`WithOnCommitConfig`、`DB.WaitOnCommit(ctx)`（可选有界
  worker pool，队列满丢弃记日志，未配置保持旧语义）。
- **Session CAS（AUD-16）**：新增可选 `session.VersionedStore`（`LoadVersion`/`SaveVersion`）；
  memory/redis（Lua 原子）/database（version 列 CAS）内置实现，版本冲突返回 `conflict`。
- **Plugin / Config 契约（AUD-17/21）**：新增 `plugin.Database` 最小接口，`Deps.DB` 收紧；
  `plugin.Register` 同一 App 单次调用契约；新增 `config.Schema` 与
  `config.CheckWithSchemas`，CLI `Options.ConfigSchemas` 接入 `config:check`。
- **Queue Lease Renewal（§9.2 遗留）**：新增可选 `queue.RenewingBackend`（`RenewLease`），
  PG/Redis 实现；Worker 新增 `WithLeaseRenewal(bool)`（默认启用，lease/3 续期，失效取消
  Handler ctx）。

### Fixed

- **ORM Hooks 并发安全（AUD-10）**：`Hooks[T]` 注册加锁、执行前快照无锁调用，`New` 始终
  初始化 hooks 消除惰性初始化竞态。
- **ORM 文件拆分（AUD-23）**：`orm/repository.go` 按职责拆分为 hooks/repository/query/
  create/update/delete/restore/mapping，公开 API 与行为不变。
- **Schedule（AUD-24）**：`Run` 校验 tick/lockTTL；重复/并发 `Run` 返回 `conflict`；
  `Add` 拒绝同名任务。
- **SMTP（AUD-25）**：`SMTPConfig.Addr()` 使用 `net.JoinHostPort` 支持 IPv6；隐式 TLS 改用
  `tls.Dialer.DialContext` 响应 ctx，host/ServerName 直接取配置 Host。
- **观测与注释（AUD-22/26）**：`docs/observability.md` 增加异步交付语义矩阵与统一字段，
  Event/OnCommit 日志标注 `delivery=in-process`；清理 Context 池化陈旧注释（Context 不再池化）。
- **Queue Deprecated 标注**：`Backend.Complete(ctx,id)` / `Fail` 标注 Deprecated（v2.0 移除），
  内置驱动继续通过 `FencedBackend` 提供所有权校验。

### 升级说明（v1.7.0）

- **无移除 BREAKING**：`api-surface -diff` 相对 v1.6.1 移除 0、新增 35；受控变更：
  - `plugin.Deps.DB` 由 `*database.DB` 收紧为 `plugin.Database` 接口（`*database.DB`
    实现，读取常用方法源码兼容；将字段直接赋给 `*database.DB` 变量需类型断言）。
  - `plugin.Register` 对同一 App 重复调用返回 `invalid_argument`（App 应启动期一次性注册）。
  - `Shutdown` 默认总预算 60s（原逐 hook 独立超时无总量上限）；忽略 ctx 的 hook 超时后
    不阻塞后续阶段，建议 hook 尊重 ctx。
  - Session 内置驱动启用 CAS：同一会话并发保存时后保存返回 `conflict`；自定义外部 Store
    未实现 `VersionedStore` 保持旧语义。
  - `OnCommit` 仅显式配置 `WithOnCommitConfig` 时启用有界池，队列满丢弃并记日志；关键
    持久事件继续使用 `queue.DispatchTx`。
  - `config.Check` 仍仅语法/存在性校验；类型化校验经 `CheckWithSchemas`/`ConfigSchemas` 显式注入。
  - Worker 默认续期对实现 `RenewingBackend` 且带 ClaimToken 的后端生效；`WithLeaseRenewal(false)`
    恢复固定 lease 超时语义。
- **覆盖率**：发布准备实测与分项基线见 `docs/coverage.md`；minor 版本不冻结 snapshots。

## [v1.6.1] — 可靠性修复与队列租约所有权（ADR-024）

### Added

- **队列租约所有权（ADR-024）**：`queue.Claimed` 新增 `ClaimToken string`；新增可选接口
  `queue.FencedBackend`（`CompleteClaimed` / `FailClaimed`）；内置 PG/Redis 驱动实现，
  Worker 自动检测启用，旧自定义 Backend 保持原 `Backend` 接口可编译（旧语义、无所有权保护）。
  租约失效返回业务码 `conflict`，Worker 记 warn 并视为已处理。
- **`risego.DatabasePinger`** 最小接口（`Ping(ctx) error`）与 `WithDB(db DatabasePinger)`：
  接入实际使用者——非 nil 时为 `/readyz` 增加 `database` 检查并注册健康路由
  （自定义同名 `WithHealthChecks` 检查优先）。
- **Redis 队列原子性**：`Enqueue`（unique 预留 + 写入）、`Claim`（弹出 + 读取 data + 写入
  claim_token + 登记 running）、`Complete`、`Fail`、`promote/RequeueExpired`、`RetryFailed`
  全部改为单条 Lua 脚本（cjson/base64 辅助），消除 Claim 崩溃丢任务、归档并发丢失窗口。
- **租约过期尝试次数**：PG `RequeueExpired` 与 Redis promote 对过期 running 任务
  `attempts+1`；达到 `max_attempts` 原子归档失败任务，其余重投。
- **PG 失败归档原子化**：`FailClaimed` 用单条 CTE/事务校验 `claim_token + status='running'`
  后归档或重排，先 INSERT 后 DELETE 的非原子窗口消除。

### Fixed

- **Queue**：`Worker.Run` 前置校验 backend/concurrency/lease/pollInterval（非法返回
  `invalid_argument` 而非 panic）；重复并发 `Run` 返回 `conflict`；`NewWorker` 复制
  `HandlerRegistry` 快照。
- **Cache.Remember**：去重键隔离 Store 身份、泛型类型、Codec 身份与 key；类型断言失败
  返回 `internal_error`；共享计算 context 在全部等待者退出后才取消，首调用方取消不毒化
  其他等待者。
- **Cache.Memory**：过期清理在写锁下按条目身份重新确认，避免 TOCTOU 误删并发新值；
  `Incr` 对非法存量值返回 `invalid_argument`（对齐 Redis INCR）；增加每 256 次修改的
  摊还过期清扫。
- **Storage.local**：改用 `os.Root` 约束根目录操作，`Put` 临时文件 + `Rename` 原子替换；
  父目录/嵌套符号链接逃逸、Delete/Get/Exists 逃逸与并发替换全部拒绝。
- **Auth JWT**：`Claims` 自定义 JSON 编解码——`exp`/`iat` 按 RFC 7519 NumericDate 输出
  秒数字、解析兼容数字与旧版 RFC3339 字符串；`aud` 解析支持字符串或数组；`NewHS256`
  复制 secret 切片（外部修改不影响已构造签发器）。
- **Config**：`Load[T]` 对指针泛型返回 `invalid_argument` 明确错误（`Load[*MyConfig]`
  不再反射 panic），推荐结构体值类型。
- **View**：`Config.Globals` 对 map/slice/array 递归冻结（深度 64/节点预算 10000，超限
  按只读契约），外部修改嵌套值不再影响已构建 Manager；文档明确 `DevReload` 生产禁用。
- **CLI**：`migrate`/`migrate:rollback`/`migrate:status`/`migrate:fresh`/`db:seed`
  使用 `cmd.Context()`；`cli.Execute` 建立 signal-aware root context，取消可传递。

### 升级说明（v1.6.1）

- **无 BREAKING**（公开 API 仅新增 + 签名收紧）：新增 `queue.FencedBackend`、
  `Claimed.ClaimToken`、`risego.DatabasePinger`；`WithDB` 参数由 `any` 收紧为
  `DatabasePinger`（`*database.DB` 已实现 Ping，现有调用方源码兼容）。
- **行为变更**：
  - 队列租约过期现在计一次尝试，达到 `max_attempts` 会进入失败归档（此前可能无限重投）；
    外部自定义 `Backend` 若未实现 `FencedBackend` 仍按旧语义运行。
  - `WithDB` 现在会注册 `/readyz` 的 `database` 检查（此前仅保存字段无读取方）；若同时
    传入同名 `WithHealthChecks` 检查则以自定义为准。
  - JWT 签发线格式改为 NumericDate 数字（解析仍兼容旧 RFC3339 字符串 token）。
  - `config.Load[*T]` 由运行期 panic 改为返回 `invalid_argument` 错误。
  - 内存缓存 `Incr` 遇到非十进制整数存量值改为报错（对齐 Redis）。
  - View `Globals` 嵌套 map/slice 变化不再影响已构建 Manager（此前仅顶层冻结）。
  - `Worker` 启动配置非法时返回明确错误；Redis 失败列表重投改为 Lua 原子重建。
- **覆盖率**：发布准备实测与分项基线见 `docs/coverage.md`；minor/patch 不冻结 snapshots。

## [v1.6.0] — 模板系统（ADR-022/023）与核心架构加固

### Added

- **`view` 包（ADR-022 M1）**：页面模板的加载、名称解析与渲染层。
  - `risego.WithViewConfig(view.Config)`：目录/`fs.FS`/后缀/空值策略/`DevReload`/
    大小上限/`Funcs`；`risego.WithViewFuncs(template.FuncMap)` 可与 `Config.Funcs` 叠加。
  - 名称 = 相对模板根目录的路径，支持子目录；同时注册「去后缀」与「带后缀」两种写法
    （`ctx.View("index/index")` 与 `ctx.View("index/index.html")`）。
  - 启动期编译为不可变模板集合，`atomic.Pointer` 发布；`DevReload` 变更后重建，
    编译失败保留旧集合并记 warn。
  - 新增错误码 `view.not_found` / `view.config_invalid` / `view.parse_failed` /
    `view.render_failed` / `view.ambiguous_name` / `view.too_large` / `view.func_invalid`
    （全部 `*errs.Error`；文件/行列只进 cause，不进 `Meta`）。
  - `ctx.View` 签名不变；`WithTemplates` 保留为手工装配逃生口。
- **ThinkPHP 风格语法层（ADR-022 M2）**：`view/internal/{parser,compiler,tmplerr}` 实现受限语法解析与转译。
  - 变量输出 `{$title}`/`{$user.name}`/`{$list.0}`/`{$name|default="游客"}`，路径支持 map/struct/切片；
    `MissingKeyEmpty` 缺失输出空串，`MissingKeyError` 返回 `view.missing_key`（struct 缺字段保持渲染错误）。
  - 条件 `{if condition="..."}`/`{elseif ... /}`/`{else /}` 与 `{present}`/`{notpresent}`/`{empty}`/`{notempty}`；
    受限表达式支持比较、`&&`/`||`/`!`、括号、字面量、`$path`、已注册函数调用，禁止任意表达式求值。
  - 循环 `{volist name="xs" id="item" key="k"}`/`{foreach name="xs" item="item"}`；`key` 切片从 1 起、map 为键本身。
  - 编译期 include `{include file="partials/header" /}`（共享上下文、双模命名、深度/循环检测）；
    `{literal}` 原样块、`{{ }}` 原样透传、CSS/JS 大括号按文本处理。
  - `view.Config` 新增 `MaxIncludeDepth`（默认 32）。
- **布局继承与错误定位（ADR-022 M3）**：
  - `{layout name="layout/base" /}` + `{__CONTENT__}`，支持布局嵌套与 `{layout name="" /}` 关闭，layout 与 extend 互斥。
  - `{extend name="..." /}` + `{block name="..."}`，支持多级继承、默认内容、嵌套 block；
    重复/未知 block、继承循环与 `MaxExtendDepth`（默认 8）在编译期报错。
  - AST 驱动逐行转译并维护行映射（`lineMap`），`html/template` 解析错误可回填到原模板文件与源行；
    include/继承错误在 cause 中附带 `Included from:` 调用链（定位信息仍不进 `Meta`）。
  - 新增错误码：`view.missing_key`、`view.cycle`、`view.depth_exceeded`、`view.unknown_block`、
    `view.duplicate_block`、`view.expr_type`。
  - 测试：`view/testdata/golden/` golden 用例、`view/compat/thinkphp51/` 对照测试、
    parser fuzz 用例、定位/安全/并发回归；文档新增 `docs/template/` 8 篇。
- **模板 M4（过滤器/Globals/开发错误页/CLI/基准，ADR-023）**：
  - 过滤器全集：`default`、`upper`、`lower`、`trim`、`length`（string 按 rune）、
    `date`（PHP 子集 `Y m d H i s`，编译期校验）、`number_format`（千分位，可选 0..10 位小数，
    half away from zero）、`json`（仍经 HTML 转义）；不提供 `raw`/`html`（S02）。
    新增错误码 `view.filter_type`。
  - `view.Config.Globals`：启动期冻结浅拷贝；渲染时与显式数据合并为新 map（显式数据优先）；
    `Globals` 为空时 `data` 原样透传，非空时支持 nil/map/struct（struct 转导出字段 map，方法不可用）。
  - 开发错误页：根包 `risego.DevErrorHandler{}`（`WithErrorHandler` 装配，仅开发）；
    `view.ErrorLocation`/`view.Location(err)` 提供只读定位；页面全量 HTML 转义，非 view 错误回退默认处理器。
  - CLI：应用内置子命令 `view:check [--dump]`、`view:list [--tree]`；
    `view.Manager` 新增 `Templates()`/`Check()`/`Compiled(name)` 与 `TemplateInfo`，根包新增 `App.ViewManager()`。
  - 新增 `examples/template/` 可运行示例、`view/bench_test.go` 基准并记录于 `docs/performance.md` /
    `docs/perf-baseline.txt`；文档新增 `architecture/configuration/api/functions/filters/
    migration-thinkphp51/ai-rules/examples` 等页面。

### Fixed

- App 生命周期加固：Shutdown 单飞幂等、hooks 独立阶段超时、Run 前清理与启动失败统一 cleanup、`signal.Stop` 配对；未调用 Routes/重复 Run 返回明确错误（保留 Use/Routes/Handler 既有 panic 契约）。
- 事务 `OnCommit` 回调逐回调 panic 隔离；嵌套 Savepoint 仅在 RELEASE 成功后向上合并回调，回滚丢弃本层回调；移除未使用状态位。
- 修复 pgx 根事务错误/panic 回滚走裸 `ROLLBACK` 未归还连接池连接的问题（改为 `pgx.Tx.Rollback`），补充 MaxConns=1 释放回归测试；修复 CI lint 未检查 `net.Listener.Close` 错误。
- `event.DispatchAfterCommit` listener panic 经 `safeCall` 隔离并继续后续 listener（保持失败记录日志语义）。
- Session Cookie 删除补全 Domain，Set/Delete 共用作用域与安全属性构造。
- Queue Worker 未提供 `WithMetrics` 时不再 nil deref（指标调用为空安全），补无指标运行单测；文档澄清 `risego_queue_lag_seconds` 需应用经 `Backend.Lag` + `SetQueueLag` 上报。

### Changed

- **Starter 页面模板改为子目录约定**（`rise new --template web|admin`）：
  - `resources/view/home.html` → `resources/view/index/index.html`；
    `resources/view/admin.html` → `resources/view/admin/index.html`；
  - bootstrap 改用 `risego.WithViewConfig(view.Config{Directory: "resources/view"})`，
    按相对路径命名（`ctx.View("index/index")`）；不再使用 `template.ParseGlob`——它只按
    文件基名注册，子目录同名模板会静默互相覆盖；
  - 已有项目模板无需改动：框架同时接受带后缀写法与 `WithTemplates`。

- **行为收紧（非 BREAKING，但需注意）**：
  - 启用 `WithViewConfig` 时，模板目录不可用/语法错误/注册名冲突在 `risego.New` 期
    panic（原行为是首次请求返回 500）。
  - `WithTemplates` 与 `WithViewConfig`/`WithViewFuncs` 同时使用在 `New` 期 panic。
  - `ctx.View` 的错误码由笼统的 `internal_error` 细分为 `view.*`。

### Docs

- 新增 `docs/template/`（总览 + 模板系统专项设计 V1.1），并入 `mkdocs` 导航与
  `doctest -strict` 门禁；ADR-022（模板系统能力增强与 API 契约）转为已采纳，
  M1 范围与后续里程碑在 ADR 头部与设计文档 §19 标注。
- 修正 README、`docs/index.md`、`docs/template/design.md` 版本/模板状态漂移；新增版本一致性测试与 CI 集成测试 DSN 非空断言。
- 补充 `docs/template/api.md` 渲染取消/超时边界契约、ADR-021 插件注册失败语义与专项审计记录。

### 升级说明（v1.6.0）

- 无 BREAKING：公开 API 仅新增（`view` 包、`WithViewConfig`/`WithViewFuncs`/
  `DevErrorHandler`/`App.ViewManager`），`api-surface -diff` 对 v1.5.0 无移除
  （新增 34 项导出符号已登记 surface）。
- **启用 `WithViewConfig` 的行为收紧**：模板目录不可用/语法错误/注册名冲突在
  `risego.New` 期 panic（原为首次请求返回 500）；`WithTemplates` 与
  `WithViewConfig`/`WithViewFuncs` 同时使用在 `New` 期 panic。
- **`ctx.View` 错误码细分**：由 `internal_error` 细分为 `view.*`（如
  `view.parse_failed`/`view.not_found`），依赖旧错误码的调用方或监控需同步。
- **Starter 页面模板**：`rise new --template web|admin` 生成子目录模板
  （`resources/view/index/index.html`、`resources/view/admin/index.html`）；
  已有项目无需改动（框架同时接受带后缀写法与 `WithTemplates`）。
- **核心架构加固**：App 生命周期/Shutdown、事务 `OnCommit` panic 隔离与保存点回调
  层级、`DispatchAfterCommit` listener 隔离、Session Cookie 删除 Domain、Queue
  Worker 无指标安全；均不改变公共 API 签名。
- **覆盖率**：新增 `view` 分项基线 81.4%（发布准备实测 81.9%）；全仓 total 实测
  70.7%（阈值 61%，基线维持现状）。minor 版本不冻结 `docs/snapshots/`。

## [v1.5.0] — 生态基础：插件机制、S3 驱动、Skills 门禁与 Starter 模板

### Added

- **session/database** `Store.RegisterPurge(r, idle, absolute)`：把过期清理注册为
  `session:purge` 每分钟任务（`PurgeScheduler` 为本地最小接口，
  `*schedule.Runner` 天然满足），应用无需自行接线；多实例互斥由 Runner 的
  LockStore 保证。
- **Redis 队列 trace 贯穿**（对齐 PG，ADR-020 能力补齐）：`queue.WithTraceID`
  写入 data hash `id:trace`，`Claim` 回填 `Claimed.TraceID`，worker 日志与
  Handle ctx 自动携带；`Complete`/归档同步清理该字段。
- **`storage.ContentType(opts)`**：读取 `PutOption` 中的 Content-Type，供
  独立 module 的云驱动使用（`putOpts` 非导出，跨模块无法自解析）。
- **`storage/s3` 独立 module**（v1.5.0 首个插件模块）：实现 `storage.Store`
  （Put/Get/Delete/URL/Exists），支持 AWS S3 / MinIO / R2；凭证走 AWS 默认链，
  错误语义与 `storage/local` 一致（未命中 `storage.not_found`）；AWS SDK 只
  进入该 module，核心 `require` 不变。CI 增加插件模块 build/test 步骤。
- **`plugin` 包（ADR-021，实验性）**：`Plugin` 契约（Name/Version/Register）+
  `Func` 函数式简写 + `Register` 顺序装配；Name 为空/重复、nil 插件/App、
  注册失败均快速失败；插件给出的业务错误码保留，未知错误补插件名上下文；
  `Deps` 承载 DB/Cache/Queue/Logger（Logger 为 nil 时自动注入 slog.Default）。
- **`examples/plugin-hello`**：最小插件装配示例（中间件 + 路由 + 显式注册），
  参与根模块 build/vet 门禁。
- **`internal/skillcheck` + CI 门禁**（ADR-021 生态项）：校验
  `.agents/skills/**/SKILL.md` 引用的包限定公开符号存在于 `api-surface.json`，
  且声明的「适用版本」不低于当前 tag 的 major.minor——防止 AI 指引与框架
  API 脱节。首次运行发现 `middleware.Auth`（不存在）并修正为
  `middleware.RequestID`。
- **`rise new --template api|web|admin`**（v1.5.0 Starter）：
  - `api`（默认）行为不变；
  - `web` 生成 `resources/view/home.html`、`public/assets/style.css`，bootstrap
    用 `html/template` 装配 `WithTemplates`，路由提供 `/` 与 `/assets/*`；
  - `admin` 在 web 基础上生成 `/admin` 页面骨架（**不含登录/鉴权**，README
    注明接 `auth`/`auth/rbac`）。
  - 模板以 `starter` + `starter-web`/`starter-admin` 覆盖层实现，共享文件按
    `.Template` 条件渲染；新增 scaffold 单测与 e2e（web 启动验证首页/静态
    资源，admin 编译验证）。
- **ADR-021 插件机制（已采纳，实验性）**：插件 = 普通 Go module + 显式注册
  （编译期链接、无全局注册表/反射发现），复用六大解耦边界、HTTP 能力、关闭
  钩子与 CLI 组合；插件版本独立，`api-surface` 只覆盖核心。

### Removed

- 仓库卫生：移除误提交的构建产物——根目录 `blog-api` / `killworker` 二进制与
  `site/`（mkdocs 输出）。模块 zip 不再包含这些文件（体积由约 50MB 降至源码量级）；
  三者已加入 `.gitignore`，`site/` 由 `docs.yml` 发布时重新生成。

### Fixed

- **cache Incr 三驱动语义统一**：保留键既有 TTL；键不存在或已过期 → 从 0 起算
  且新键无 TTL（对齐 Redis INCRBY）。修复前 memory 每次 Incr 丢 TTL 并永久化、
  database 复用过期旧值导致永不重生。覆盖三驱动单测 + PG 集成用例。
- **cache/database PG 分支 Incr 必然失败**：`value::text` 对 BYTEA 取到 `\x`
  转义串，`::bigint` 报错；改用 `convert_from/convert_to`（此前无 PG 集成覆盖）。

### Changed

- 发布清单改为通用流程（附 v1.0.0 ~ v1.4.0 历史记录）；API 兼容判定统一为
  `internal/apisurface -diff`（ADR-015），`gorelease` 停止使用；文档快照策略
  收敛为「仅 major 冻结 `docs/snapshots/`」。
- 同步版本声明：`docs/index.md`、README 里程碑与 ADR 索引范围（001…021）；
  文档 01 补 v1.1–v1.5 实绩表，文档 05 的 CI/兼容条目对齐现状。
- 文档能力矩阵同步：`docs/observability.md` 与 `docs/queue-contract.md` 的
  trace 条目改为 PG/Redis 双后端；README 已知限制移除 cache Incr 与 session
  清理两处（已修复）。

### 升级说明（v1.5.0）

- 无 BREAKING：公开 API 仅新增（`plugin`、`storage.ContentType`、
  `session/database.RegisterPurge`），`api-surface` 无移除。
- **cache `Incr` 行为修正**：统一为「保留既有 TTL；键不存在/已过期从 0 起算且
  新键无 TTL」。依赖旧行为（memory 丢 TTL、database 复用过期值）的代码需复核；
  Redis 语义不变。
- **Redis 队列 trace**：新增 data hash 辅助字段 `id:trace`，旧任务缺省空串，
  无需迁移；`RetryFailed` 重投不保留 trace（与 PG 一致）。
- **plugin 包为实验性**：契约可能在 v1.5.x 内调整，官方 `storage/s3` 先行验证。
- **storage/s3 为独立 module**（`storage/s3/v0.1.0`）：AWS SDK 不进入核心
  `require`；生成项目按需 `go get github.com/baibanser/risego/storage/s3`。
- **Starter 模板**：`rise new` 生成的 `go.mod` 指向 v1.5.0；已生成项目无需
  变更，升级 CLI 后仅影响新项目。
- 文档快照：`docs/snapshots/v1.5.0/`（major 冻结）。

## [v1.4.0] — 开发体验（DX）、ORM 能力、队列可靠性、方言体系与可观测性（ADR-016~020）

### Added

- **A1** form 绑定复杂类型矩阵（docs/03 §8.1 第 4 条）：`time.Time`/
  `*time.Time`（RFC3339，与 JSON 路径语义对齐）、嵌套 struct 展平递归
  （自带标签 fail-fast 报错）、切片重复键（替换此前只取首值）、数组精确
  长度；map/func/chan 等不支持 → 报错（**修复静默丢弃**）。
- **A2** 路由承诺落地（docs/03 §7/§8.2）：**405 包络**（路径命中 pattern
  但方法不符 → `method_not_allowed` + Allow 头，修复前一律 404）；
  `Resource` 子集注册（仅注册实现存在的方法，零方法集注册期 panic；
  参数放宽为 `any`，调用形式不变）；`GroupOption.Name` 落地
  （route:list 展示分组名，修复 no-op）；`Context.ParamUUID`（审计 F-10）；
  `App.WithTrailingSlashRedirect`（默认关闭，审计 F-12）。
- **A3** `rise doctor` 五旗标：`--database`/`--redis`（强制执行，缺失即
  失败）、`--config`（config.Check 七件套 + .env 提示）、`--security`
  （.env 权限 0600 + 常见密钥长度，值不打印）、`--environment`（Go/OS/
  arch 与 .env 键清单，信息输出）；`cli.CheckEnv` 导出（config:check 与
  doctor 共用，行为不变）；cmd/rise 测试从零补齐。

### Changed

- **A1** Bind 解析/绑定错误状态 **500 → 422**：对齐 docs/06 §4
  invalid_argument 契约（此前 `errs.Wrap` 默认 Status=500 属契约违背）；
  错误消息由类型名改为字段路径（嵌套用 A.B 形式）。
- **A2** 未注册的 Resource 方法与「路径命中但方法不符」请求由 404 改为
  **405 包络**；`ParamUUID` 签名由文档冻结的 `(string)` 修订为
  `(string, error)`（string-only 无法走错误包络）。
- **A2** `ToHTTPHandler` 从 docs/03 §10.4/§12 移除（冻结签名无法正确
  实现，ADR-016；`WrapHTTP` 保留）。

### 升级说明

- 无 BREAKING（v1.4.0 minor 允许的行为收紧均在此登记）：
  - form/query 绑定遇到不支持类型（map 等）不再静默丢弃，改为 422；
  - JSON 解析错误 500 → 422（对齐 docs/06 既有承诺）；
  - Resource 未实现的方法 → 405（此前 404 或要求 501 占位）；
  - `ParamUUID` 调用方式从假想的 string 返回改为 `(string, error)`。
- doctest/api-surface 门禁不受影响（A2 新增符号已登记 surface）。

### ORM 批次 Added（v1.4.0 B，ADR-017）

- **B1** `Builder[T]` 透传补齐（docs/04 §5.3「条件方法与 database 同名
  同义」兑现）：Join/LeftJoin/RightJoin、WhereRaw（S01 语义保留）、
  WhereJSONPath/OrJSONPath/WhereJSONContains/OrJSONContains/
  WhereJSONKeyExists、Or 系六件、Upsert/Increment/Decrement 写终结。
- **B2** Repository 批量操作：`CreateAll`（固定列集 + created/updated
  零值自动填充，主键由 DB 默认填充）、`UpdateByIDs`/`DeleteByIDs`
  （IN 占位符 + 软删除过滤 + updated_at 维护；返回受影响行数）。
- **B3** `sql.Scanner` 自定义类型读取支持：非同型驱动值经 Scanner 装载
  （指针字段先分配元素）；mapRows 错误统一带列名上下文。

### ORM 批次 Fixed（v1.4.0 B，ADR-017）

- **B3** decimal.Decimal 等自定义类型在 MySQL/SQLite 的 ORM 读路径
  scanFail（DECIMAL 列驱动返回 []byte，setValue 无 Scanner 支持）——
  修复读取断裂（PG 同型直通不变）。
- **B3** `First` 的映射错误不再被 wrapDB 包装（保留 Scanner/列上下文，
  code 仍为 internal_error）。

### ORM 批次 升级说明（v1.4.0 B）

- 无 BREAKING。`CreateAll` 主键由 DB 默认填充（RETURNING 回填不适用，
  需回填用事务内逐条 Create）。
- `UpdateByIDs`/`DeleteByIDs` 返回受影响行数、部分命中不报错——与
  单条方法的 0 行 → ErrNotFound 语义刻意区分（ADR-017）。
- `Builder.Upsert/Increment/Decrement` 为原样转发，不校验列白名单
  （跨表/聚合列场景），主键/软删列由调用方自律。
- `First` 映射错误保留列上下文：依赖旧吞错行为的调用方需调整。

### Queue 批次 Added（v1.4.0 D，ADR-018）

- **D** `queue.DispatchTx(ctx, tx, job, opts...)`：Transactional Outbox——
  job 与业务写**同事务原子提交**（事务内直插 rise_jobs，业务回滚则任务
  回滚；无 relay 进程/投递丢失窗口）。仅 PostgreSQL（运行时方言守卫）；
  显式传 tx（不经 ctx 探测）。
- **D** `(*PostgresBackend).EnqueueTx`：事务内 INSERT（unique 谓词 +
  ON CONFLICT DO NOTHING，与 Enqueue 静默语义一致）。
- **D** 投递侧指标：`queue.WithDispatchMetrics(m)` option 注入
  （`risego_queue_jobs_total{result="enqueued"/"enqueue_failed"}`）。
- **D** `docs/queue-contract.md`：队列责任边界集中契约（投递语义/唯一
  任务/租约与重试/失败管理/可观测性/责任边界汇总表）。

### 方言批次 Added（v1.4.0 C，ADR-019）

- **C3** `docs/db-dialects.md`：三库 × 功能契约矩阵（JSON 路径/Upsert/
  主键回填/事务/锁/DDL 映射/队列/cache/session 支持度，三类标注：
  一致/文档化差异/PG-only）。
- **C1c** `schema.Table.PrimaryKey`（复合主键）、`schema.NewBuilder`
  生产构造器、`schema.Table.TimestampTZNow`（raw def 走 mapDefault）。
- **C1d** `database.CommandTagFromSQL` / `database.NormalizeDriverValue`
  导出（mysql/sqlite adapter 双份重复实现去重，逻辑逐行移动）。

### 方言批次 Fixed（v1.4.0 C，ADR-019）

- **C2** `WhereJSONContains`/`OrJSONContains`/`WhereJSONKeyExists` 非 PG
  守卫报 `invalid_argument`（此前渲染无效 SQL：MySQL 的 `@>`、SQLite 的
  `col ? key` 与占位符冲突；PG 渲染回归不变）。
- **C1** 方言知识副本消除：schema.q 引号复用 QuoteIdent（C1a）；
  migrate.ensureTable / rbac.EnsureTables 走 schema.Builder 渲染
  （C1b/C1c，消除第三/第四份类型映射副本，rbac MySQL 分支零测试盲区
  由渲染断言覆盖）；normalizeDriverValue/commandTag 去重（C1d）。
- **C2** docs/04 §4.3/§8 PG 视角过时表述修正（参数化/InsertGetID/
  迁移锁方言中立化）。

### 可观测性批次 Added（v1.4.0 E，ADR-020）

- **E1** `Context.SetTraceID` 同步 c.Logger()——Trace 中间件装配后
  handler/service 日志自动携带 trace_id（兑现总纲 §11.1/docs/03 §4.2
  承诺）。
- **E2** Queue trace 贯穿：`queue.WithTraceID(tid)` option（Dispatch/
  DispatchTx）→ rise_jobs.trace_id 列（EnsureTables 自动 ALTER）→
  claimSQL RETURNING → worker 注入 Handle ctx（`queue.TraceIDFrom(ctx)`
  / `queue.WithTraceIDValue`）+ 日志带 trace_id。仅 PG 后端。
- **E3** `risego_queue_job_duration_seconds`（histogram, queue/result）
  ——Worker 执行耗时指标补齐；TestMetricNamesFrozen 更新。
- **E4** AccessLog 新增 `error_code` 键（*errs.Error 时，总纲 §11.1）。
- **E5** `rise doctor --migrate`：版本表健康检查（行数/最近 batch）。
- **E6** `docs/observability.md`：slog 键名清单/指标全集/trace 方案/
  默认仪表盘建议。

### 可观测性批次 升级说明（v1.4.0 E）

- rise_jobs 新增 trace_id 列：EnsureTables 首次运行自动 ALTER
  （ADD COLUMN IF NOT EXISTS），存量部署无需手工迁移。
- Redis 队列后端不携带 trace（Claimed.TraceID 恒空，能力差异）。
- AccessLog 日志新增 error_code 键——日志采集解析器需同步。
- 指标冻结清单新增 queue_job_duration_seconds——采集/仪表盘需同步。
- worker 失败路径新增 Warn 级 "job failed" 日志（含 trace_id）。

### 方言批次 升级说明（v1.4.0 C）

- `WhereJSONContains`/`OrJSONContains`/`WhereJSONKeyExists` 非 PG 下
  此前渲染无效 SQL（无正确消费者），现返回 `invalid_argument`。
- rbac 四表 SQLite 下 BIGINT 列（原 INTEGER）——类型亲和等价。
- Dialecter 接口与 toSQL/占位符机制本轮不动（回归盲区，ADR-019 拒绝项）。
- 覆盖率基线调整：schema 分项 81.0 → 80.1（q 委托重构摊薄 0.84pp，
  渲染断言等价）；JSON 守卫新增 database 分项测试。

### Queue 批次 升级说明（v1.4.0 D）

- DispatchTx 仅 PostgreSQL 事务（运行时守卫；SQLite/Redis 场景按
  ADR-010/008 边界排除）。
- 事务内同 Unique(key) 二次投递 → ON CONFLICT DO NOTHING 静默。
- 指标经 `queue.WithDispatchMetrics` 注入（metrics 无全局单例，
  metrics.New 注册全局 Prometheus collector 不能包级自建）。
- 覆盖率基线调整：`DispatchTx`/`EnqueueTx` 主路径由 PG 集成测试覆盖
  （本地 skip），quality 口径 queue 分项基线 49.9 → 46.5（integration
  口径报告将体现真实覆盖）。

## [v1.3.4] — 稳定性收官：Redis 队列正确性、行为缺陷修复、门禁基建与完整示例

### Fixed

- **Q1**（P0）Redis 队列驱动（`queue/driver/redisbackend`）正确性专项：
  - `Fail` 重排时回写 `attempts` 到 data hash（原 `nextAttempt` 被丢弃，
    失败任务无限重试、永不入档，对齐 PG 驱动语义）。
  - `Enqueue` 的 unique 检查独立执行：原实现在管道 `Exec` 前调用
    `Result()`，恒得零值，**带 UniqueKey 的投递实际总被 Discard**。
  - unique 键生命周期对齐 PG：任务 pending/running 期间持有，
    `Complete`/归档释放，重排保留；投递失败回滚占位。
  - `promote` Lua 按 data hash 中的 prio 重算 score（原统一 `zadd 0`
    丢失优先级），并返回 `(due, expired)` 计数、不再吞错误。
  - `RequeueExpired` 返回真实重投数量（原恒 0，违背接口契约）。
  - `RetryFailed` 保留原 `MaxAttempts`（原硬编码 5）与优先级；
    Del+RPush 改 `TxPipeline`；手拼 JSON 改结构体序列化。
  - `Claim` 兼容旧格式（attempts/max 内嵌 JSON）存量任务。
  - 新增 `redis_test.go`（miniredis，9 用例），含无限重试核心回归。
- **Q2** 限流器 IP 语义：默认键改 `Context.ClientIP()`（去端口的直连 IP），
  换 TCP 连接（端口变化）不再可绕过限流；`LoginRateLimit` 同步换键。
- **Q3** cache 三驱动 `Expire(Forever)` 统一为「清除过期 = 永久」：
  database 驱动原把 -1 当负时长（键立即失效）、redis 驱动原 -1 原样传
  go-redis（键立即删除）、memory 驱动原仅保留旧 TTL 未清除。
  memory 驱动补齐 `Expire(ttl<=0)`/`AcquireLock(ttl<=0)` 校验。
- **Q4** schedule 互斥锁 TTL 与任务时长解绑：锁 TTL 硬编码 2 分钟导致
  长任务互斥失效；持锁期间每 `lockTTL/3` 自动续期，续期失败取消任务
  （宁可漏跑不可双跑）；`Run` 停机等待在跑任务完成（WaitGroup）。
- **Q5** ORM 元数据最终列名校验：重复列名检查改在 ADR-004 时间戳列替换
  **之后**（修复残留缺口：普通字段声明在嵌入 Model 之前时被替换后的
  时间戳列静默覆盖、`cols` 重复列）；`WithTimestampColumns`/
  `WithDeletedAtColumn` 参数合法标识符校验；created/updated 列必须
  `time.Time`、deleted 列必须 `*time.Time`（构造期报错，修复前时间戳
  会静默丢失写入）。
- **Q9** `docs/adr/ADR-008` 补文件（CHANGELOG v1.1.0 曾引用但文件缺失）；
  doctest 增加 ADR 索引一致性校验（索引登记但缺文件即 CI 失败）。
- **Q12** `WhereJSONPath`/`OrJSONPath` 运算符精确白名单：`^[=!<>]+$` 收紧为
  `^(=|!=|>=|<=|>|<)$`，拒绝 `==`、`!`、`><` 等合法字符组成的无意义组合
  （非注入问题，契约严谨化）。
- **小项** `Backend.Lag` 契约收口（按驱动语义文档化：PG=积压秒数、
  Redis=ready 条数，ADR-008 移除"待对齐"悬置项）；doctest 失败不再残留
  `doctest-tmp-*` 临时目录（此前会被 apisurface 根目录扫描误判为包，
  已加双向防御）。

### Added

- **Q2a** `Context.RemoteIP()`（去端口直连 IP，单一来源）与
  `Context.ClientIP()`（受信代理解析：XFF 从右向左取第一个非受信跳，
  全受信取最左，缺失/非法回退直连）；`App.WithTrustedProxies`（CIDR，
  非法构造期 panic）。默认空 = 不信任任何代理，XFF 一律忽略（S15 语义不变）。
- **Q2b** `middleware.RedisRateLimit`/`RedisRateLimitKey`（S14 兑现）：
  ZSET 滑动窗口 Lua 原子实现，多实例部署可用；Redis 故障报错不静默。
- **Q3** `cache/database` 驱动实现 `LockStore`（复用 rise_cache 表，
  锁键 `lock:` 前缀，过期占位自动回收）。
- **Q4** `cache.LockExtender` 可选接口（`ExtendLock`，三驱动实现）；
  `schedule.WithLockTTL`。
- **Q6** 覆盖率分项棘轮门禁：`coverage-check.sh` 在 total 门禁外新增逐包
  分项棘轮（`docs/coverage-baseline.txt` 锁 22 包实测值，留 0.5pp 余量；
  块去重取 max count 后语句加权聚合；新包必须登记基线防绕过）；
  integration job 新增数据层覆盖率报告步骤（报告模式，真实基线待首个
  CI 运行产出后再挂同款棘轮）。核心包 ≥80%/数据层 ≥85% 为目标值，
  逐版本逼近（docs/coverage.md 重写）。
- **Q7** Doctest 严格模式：`-strict` 下存在非可编译 go 代码块即 CI 失败；
  扫描范围扩展 `./docs ./examples`；`docs/snapshots/`（冻结快照）排除；
  文档围栏迁移 38 处（API 契约伪码 → ```text；可编译 package 块保留）。
- **Q8** `examples/blog-api` 升级为官方完整垂直切片：bootstrap 唯一装配点
  + config.Load（ADR-007）+ app/api 四层分层（controller/service/model/
  validate/job）+ migrations 清单（0001/0002）+ Seeder（RBAC + demo 用户）
  + Queue 异步全链路（创建文章 → DispatchDB 派发 post.summarize →
  queue:work 消费 → 摘要落库，幂等消费）+ 响应 DTO；README 双终端
  全流程演示。
- **Q10** API 兼容性门禁（ADR-015）：`apisurface -diff` 对相对基线
  （PR=merge-base / push=上个 tag）移除或改名的导出符号即 CI 失败；
  新增仅报告；逃生口 `API_SURFACE_ALLOW_REMOVALS=1`。机检范围是符号
  集合，签名变更仍靠人工 + ADR（语义级比对留 v1.4 评估 apidiff）。
- **Q11** `session/database.Store.Purge(ctx, idle, absolute)`：双超时条件
  批量清理过期记录（500 行/批循环）；`idle/absolute` 均为 0 时以构造参数
  `ttl` 作为 idle 阈值（**ttl 参数自此生效**，构造签名不变）。
- **Q13** 根包按 ADR-001 / 文档 03 §6 re-export errs：新增 `risego.ErrXxx`
  8 个框架哨兵与 `NewError`/`Wrap`（此前文档"已定"但代码未落地）；
  `internal/apisurface` 补扫仓库根目录，`api-surface.json` 新增 `risego` 条目。
- **Q14** `paginate` 包新增测试（LastPage 边界、CursorResult 零值语义），
  此前该包零测试。

### Changed

- **Q13** `api-surface.json` 包键改为完整导入路径（修复同名键冲突：
  cache/memory、session/memory、session/redis 与顶层 memory/redis 同键、
  database 曾有三条同名记录）；`apisurface -diff` 增加跨包移动识别
  （符号在本包消失但存在于其他包 → 报「移动」而非移除，消除包键调整
  与包迁位的假阳性）。
- **Q3** `cache/database` 移除 `Incr` 的 MySQL 两步非原子分支：MySQL 方言
  显式返回 `invalid_argument`（与包文档"仅 PG/SQLite"口径一致）。
- **Q3** `cache/memory.ReleaseLock` 非持有者/已过期返回 conflict 错误
  （原静默 nil；`cache.Lock` 的 release 闭包吞错，调用方无感）。

### 升级说明

- 无 BREAKING。`cache.LockExtender` 为新增可选接口（未扩展现有
  `LockStore`），外部实现不受影响；schedule 仅对实现了该接口的 locker
  启用自动续期。Redis 队列驱动为行为修复：存量延迟任务缺辅助字段时
  attempts/max 按 JSON 内嵌值或默认值回退，向前兼容。
- `WhereJSONPath` 传入非契约运算符（如 `==`）此前静默生成 SQL，现返回
  `errs.ErrInvalid`（Q12）。
- schedule 锁续期失败会取消任务；`Run` 返回即代表全部在跑任务已完成
  ——依赖旧行为（cancel 后立即返回）的调用方需调整。
- ORM 时间戳/软删除列的类型守卫：此前"能用但时间戳静默不写"的模型
  （created/updated 非 time.Time、deleted 非 *time.Time）现构造期报错。
- 文档 PR 影响：新增 ```go 围栏的文档示例必须可编译或改标 ```text
  （Q7 -strict 门禁）。
- 有意移除/改名导出符号的 PR 会被兼容门禁拦截：须附 ADR + CHANGELOG
  迁移说明并设 `API_SURFACE_ALLOW_REMOVALS=1`（Q10/ADR-015）。
## [v1.3.3] — 稳定性专项：安全修复 + 数据库契约 + CI 恢复

### Security（P0）
- **SEC-001** `WhereJSONPath`/`OrJSONPath` SQL 注入修复：path 严格校验
  （`$.seg[.seg]` 白名单，引号/注释/运算符拒绝）；PostgreSQL 生成
  `col #>> $n`（路径段数组作为绑定参数，SQL 中不出现 path 字面量）。
  MySQL/SQLite 保留既有 `->>'path'` 字面语法（path 已校验）。新增注入回归
  测试与 PG 集成用例。
- **SEC-002** Session Cookie 强制校验：`__Host-` 前缀强制 `Secure`/`Path=/`/
  无 Domain；SameSite 仅接受 Strict/Lax/None 且 None 必须 Secure；默认配置
  自动合法；`middleware.Session` 构造期非法配置 panic 快速失败。新增
  `session.Config.Validate`（API surface 新增）。
- **SEC-003** RateLimit key 淘汰机制：惰性淘汰（idleTTL=2×window）+ 低频
  清扫（每 32 次 allow）+ maxKeys=65536 上限驱逐，防止无界内存增长；
  清理全程持锁无竞态，`-race` 通过。
- **SEC-004** Context 取消池化：基准实测池化无收益（`Response.reset` 每次
  `make(http.Header)`，复用比新建多一次分配）且生命周期复杂，每请求新建，
  彻底消除跨请求数据串用；保留请求隔离回归测试。

### Changed（P1，行为契约明确化）
- **CORE-004** 默认 LIMIT 0 安全空集契约写入文档 04 §4.2/ADR-005：
  未声明读取范围的读查询返回空集是框架安全策略，框架内部所有读取路径
  均已显式声明范围；补 ORM 读路径契约测试。
- **CORE-003** `Value`/`Get`/`QueryRaw` 返回类型契约统一：文本类列
  （VARCHAR/TEXT/JSON 等）三库一致返回 `string`（适配器按列类型把驱动
  `[]byte` 归一）；BLOB 保持 `[]byte`；NULL → `nil`；MySQL DATETIME 经
  `parseTime=true` 为 `time.Time`。
- **CORE-001** 命名路由 `Router.URL` 参数按路径段转义（`url.PathEscape`）；
  缺失参数替换前检查（防绕过）；新增多余参数检查（返回 `errs.ErrInvalid`）；
  空参数值允许生成空段。
- **CORE-005** 嵌套事务错误传播契约明确（实现不变，修测试）：内层失败
  ROLLBACK TO SAVEPOINT 且错误返回调用方；捕获后继续 → 外层可提交；
  透传 → 整体回滚；panic 整体回滚。PG 集成测试拆为四契约用例
  （修正原「透传却断言 nil」的矛盾断言）。
- **CORE-007** ORM 元数据构造期校验：重复列名（含导出嵌入结构体展平冲突）、
  非法表名/列名一律报错（原静默覆盖）；校验失败不写 metaCache。

### Fixed（P1/P2）
- **CORE-002** migrate `currentBatch` 表名引用方言化：MySQL（非 ANSI_QUOTES）
  下不再因硬编码 PG 双引号报错，Migrate/Rollback/Fresh/Status 全流程可用。
- **CORE-006** PG 迁移锁改 `pg_try_advisory_lock` + 100ms 退避重试：等待可
  取消（ctx 取消返回带时长诊断的错误）、不长期占用池连接（原阻塞式锁
  在多 Runner + 小连接池下可能饥饿僵持，CI 超 10 分钟）。
- **DEV-001** 统一 Go 版本到 1.27：go.mod/README/CI 矩阵/doctor/starter
  模板一致；CI 加 `GOTOOLCHAIN=local` 禁止隐式工具链下载（audit F-16）。
  **原 CI 矩阵 1.24/1.25/1.26 在 GOTOOLCHAIN=auto 下实际都跑 1.26 工具链，
  属虚假兼容；本次正式放弃 1.24/1.25 兼容承诺。**
- **DEV-002** golangci-lint 固定 v2.16.0；`.golangci.yml` 迁移到 v2 配置语法
  （v1 键在 v2.16.0 下被静默忽略）；修复全部 45 项 lint 问题（errcheck/
  govet/unused/staticcheck/ineffassign），分层规则适配新匹配语义。
- **DEV-003** 脚手架 E2E：显式 `go mod tidy` 依赖准备阶段 + `GOPROXY=off`
  构建验证独立可构建；starter 模板 require 版本与 CLI Version 常量联动。
- **DEV-004** CI 全流程恢复：coverage 62.0%（≥61%）、doctest 8/8、
  bench-check 改 min-of-5 采样消除共享 runner 误报（阈值不变）、
  govulncheck 固定 v1.11.0、API surface 无非预期变化。
- **DEV-005** 版本与文档统一：README 状态/安装命令/已知限制、CHANGELOG。

### 升级说明
- Go 最低版本 1.24/1.25 → **1.27**（DEV-001）。
- `WhereJSONPath` 生成的 SQL 形态由 `col->>'$.path'` 变为 `col #>> $n`
  （PG），功能等价；直接断言旧形态的代码需调整。
- MySQL/SQLite 下 `Value`/`Get` 的文本列返回值由 `[]byte` 变为 `string`。
- 非法 ORM 模型（重复列名/非法标识符）此前静默工作，现构造期报错。
- `Router.URL` 多余参数此前被静默忽略，现返回 `errs.ErrInvalid`。

## [v1.3.2] — 非 pgx 事务支持（ADR-014）+ migrate/tx SQLite 化

### Added
- **SQLTx / TxStarter 接口**（ADR-014）：非 pgx 后端事务——适配器 `*sql.Tx` 包装
  （Query/Exec/Commit/Rollback + IDInsertExecer + Dialecter）；`Transaction` 按后端
  路由（pgx 路径零改动；MySQL 隔离级别映射 sql.Level*，SQLite 忽略）。
- **migrate SQLite 化**：ensureTable SQLite 分支（INTEGER AUTOINCREMENT +
  datetime('now') 默认值）；migrate 全流程（Migrate/Status/Rollback）跑在 SQLite 上
  （无需 Docker/PG）。
- **tx 单测组**（sqlite）：生命周期提交可见/回滚不可见/panic 回滚、嵌套 SAVEPOINT
  语义验证、OnCommit 钩子（原子计数防竞争）、TxGuard 适配器路径、隔离级别忽略。

### Fixed（migrate SQLite 化暴露的 safe-LIMIT-0/语义缺陷家族）
- **migrate.currentBatch 用 SUM(batch) 当批次号**（M3 起）：Rollback/Fresh 定位错
  批次（batch>1 时静默 no-op）、Migrate 批次号错乱——改 MAX(batch)。
- **Rollback/Fresh 批次查询无界 Get**：safe-LIMIT-0 → 恒空集 → Rollback 自 M3 起静默
  no-op——显式 NoLimit（Rollback/Fresh 两处 + appliedDetail 共三处）。
- **schema mapDefault SQLite 缺 now() 映射**：`DEFAULT now()` SQLite 语法错误——
  映射为 `(datetime('now'))`。
- **嵌套事务回滚语义修复**（ADR-014 伴随修正）：内层 run 失败不再全量 ROLLBACK
  （原实现外层 ROLLBACK TO SAVEPOINT 静默失败、整个事务被中止）——按文档 04 §7.5
  语义仅回滚内层 SAVEPOINT。

### Misc
- coverage 棘轮 58% → **61%**（实测 61.6%，**60% 目标达成**；ADR-014 解锁
  migrate/tx 补测）。docs/coverage.md 更新。

## [v1.3.1] — 收尾轮：coverage + TTL 缓存 + 示例 + docs 站点

### Added
- **rbac.NewStoreWithCache(db, ttl)**：权限查询 TTL 缓存（ADR-013 预留）——默认关
  （NewStore 行为不变）；任一写方法清空整个缓存（保守正确，ADR 注明细化方向）。
- **examples/blog-api RBAC 用法**：EnsureTables/SeedDefaults/rbac.Middleware/
  RequirePermission 全链路接线 + README curl 演示步骤。
- **docs 站点骨架**（MkDocs + material）：mkdocs.yml（docs 零拷贝复用）+ docs/index.md +
  `.github/workflows/docs.yml`（v* tag 自动部署 Pages，strict 构建已验证）。
- 测试补齐：queue 单测（fake Backend 全分支：成功/重试/未知 handler/还原失败/panic
  恢复/优雅停机 + backoff 表驱动）；session/database + cache/database 驱动 sqlite 生命周期；
  middleware/locale、database/errors（wrapDB 映射）、metrics/schedule、form 解析、
  cli db:seed/config:check ConfigDir 分支。

### Fixed（补测暴露的真实缺陷）
- `session/database.Destroy` 丢失 id 绑定参数（占位符带参数缺失，PG 同样会失败）。
- `cache/database` 三处方言缺陷：Delete 缺 nil 守卫（成功路径也报错）、`now()`
  SQLite 不存在（Get/Exists/Expire 改参数绑定）、Incr PG 专属 `::` 语法（三方言分支）。

### Misc
- coverage 棘轮 53% → **58%**（实测 58.3%；60% 目标依赖 QueryExecer 事务扩展
  ——migrate/tx 的 SQLite 化前置，记为后续项）。docs/coverage.md 更新。

## [v1.3.0] — RBAC 主线（ADR-013）

### Added
- **RBAC 四表约定**（ADR-013，v1.3 冻结）：roles / permissions / role_permissions / user_roles；
  `rbac.EnsureTables` 幂等建表（PG/MySQL/SQLite 方言感知）；不加 FK（跨方言可移植，文档注明取舍）。
- **auth/rbac 新包**：Role/Permission 模型（orm.Model，软删除）；Store——Grant/Revoke 授权、
  Assign/Revoke 角色、PermissionsForUser（多角色聚合 JOIN + 软删除排除）、RoleNamesForUser；
  复合主键关联表直 SQL（方言分支，ADR-013 §3）。
- **rbac.Middleware(issuer, store)**：Token 认证 + 自动查表装配 Principal.Permissions——
  RequirePermission/defaultCan **零配置生效**（收权即时生效，权限实时查 DB）；
  `middleware.TokenAuthWithEnrich` 可注入扩展（TokenAuth 行为不变）。
- **SeedDefaults 幂等种子**（只增不减）；配合 `cli db:seed` 使用。
- 测试：sqlite 生命周期 + 中间件 e2e（200/403/401/通配/收权即时生效）+ PG 集成（真实环境）。

### Note
- 权限实时查 DB 不进 JWT（吊销即时生效）；性能优化（TTL 缓存）留待后续 minor（ADR-013 §3）。
- 无 BREAKING：TokenAuth 行为不变，rbac.Middleware 为可选替代。

## [v1.2.0] — v1.2 首轮：MySQL 方言 + UUID 补全

### Added
- **MySQL 方言**（ADR-012）：`database.Dialect/Dialecter/IDInsertExecer/SingleConnLocker` 接口；
  toSQL 方言分支（MySQL 保留 ?）、标识符 backtick、`Upsert` ON DUPLICATE KEY 渲染；
  `database/mysql` 适配器（parseTime DSN + LastInsertId + GET_LOCK 单连接锁）；
  schema `WithDialect` 三方言类型映射；migrate GET_LOCK 互斥 + 方言版本表；
  `orm` 五写方法方言化（Create：PG RETURNING / 非 PG LastInsertId / uuidPK 客户端 UUID v4）。
  **边界**：queue 仍 PG/Redis-only（MySQL 部署用 Redis 队列）；MySQL 版本基线 8.0+。
- **CursorPaginate UUID 支持**（ADR-011 遗留补全）：composite cursor (created_at, id)，
  展开 WHERE 形式跨方言一致；模型无 created_at 列时报错。
- **关联加载 string 键变体**（ADR-011 遗留补全）：`LoadHasManyStr/LoadBelongsToStr/LoadHasOneStr`
  （UUID 主键关联；内部泛化内核 K comparable，int64 API 不变）。
- **MySQL 集成测试**：QueryBuilder CRUD 平价 / ORM 生命周期（int64+UUID）/ migrate 流程 +
  GET_LOCK；CI integration job 增 mysql:8.0 service 容器。
- `database.QuoteIdent(name, dialect)`、`schema.Builder.WithDialect`（ADR-010 预留 API 落地）。

### Fixed

以下缺陷由「真实本地 PG 首次跑通框架集成测试」暴露（与 v1.0.2 First/Value LIMIT 同源盲区）：
- **orm.Save 双 updated_at 赋值**（PG 42601）：insertValues 含时间戳列 + 显式 updated 分支
  重复——SET 列排除 created_at/updated_at（created 不随 Save 更新）。
- **队列唯一任务 ON CONFLICT 缺谓词**：partial unique index 要求 conflict target 带同款
  WHERE 谓词——Enqueue 唯一路径改用带谓词直接 SQL。
- **CursorPaginate 恒语法错误**：Build 安全默认 LIMIT 0 与手工 LIMIT n+1 撞车
  （"LIMIT 0 LIMIT n"）——cursorQuery 显式 NoLimit（int64 真实 SQL 路径从未被测过的盲区）。
- **kill -9 测试三处缺陷**：Sum(id) 当计数用（改 Count）、repoRoot 路径错一层、
  killworker 未同步 v1.1.0 Backend 重构。
- 集成测试 updated_at 验证段对已软删除行 Find 忽略错误后解引用必 panic——重写。
- 性能基线重生成（ORMMapRow/MemoryStoreGetRaw 判定机器噪声）。

## [v1.1.2] — coverage 阈值固化 + 中梯队四件

### BREAKING
- ORM `Find/UpdateByID/Delete/Restore` 签名 `id int64` → `id any`（ADR-011 UUID 主键支持；
  int64 调用方源码兼容，仅方法值显式引用签名处受影响）。

### Added
- **coverage 阈值固化**（棘轮）：`scripts/coverage-check.sh`（total ≥ 53%）入 CI。
- **zstd 压缩**：Compress 中间件 zstd 优先回退 gzip；Accept-Encoding 解析升级（q=0 拒绝）；
  writer sync.Pool；**Vary: Accept-Encoding 对所有可压缩响应设置**（修缓存一致性隐患）。
- **UUID 主键**（ADR-011）：`orm.WithUUIDPK[T]()` + `orm.UUIDModel`；
  Create 经 RETURNING 回填 DB 生成 UUID；`Table.UUID(name).Default(...)`；
  CursorPaginate 对 uuidPK 模型显式拒绝（UUID 非单调，v1.2 评估）。
- **decimal pgx codec**：`database.Options.AfterConnect` 透传 + `database/decimal.Register`
  （shopspring/decimal 依赖隔离于子包）；NUMERIC ↔ decimal.Decimal round-trip（真实 PG 验证）。
- **i18n 深化**：422 validate 字段消息经 translator 翻译（key=validate.<rule>，D08 落地）；
  `middleware.Locale` 会话优先 Accept-Language 兜底。

### Fixed
- myapp go.sum 补齐 yaml.v3 条目（risego/config 引入，go mod tidy）。

## [v1.1.1] — v1.1.x 第二梯队

### Added
- **命名路由 + URL 反向生成**（文档 03 §7.2.5 P1）：`r.Named(name).Get(...)` 链式注册、`app.RouteURL(name, params)` 反向生成；命名冲突注册期 panic。
- **资源路由 r.Resource**（文档 03 §7.2.6 P1）：RESTful 五方法自动注册（Index/Store/Show/Update/Destroy），支持部分实现。
- **Cursor keyset 分页**（文档 04 §6 P1）：`paginate.CursorResult[T]`、`orm.Builder[T].CursorPaginate(ctx, cursor, limit)`——主键 keyset（`WHERE pk > $cursor ORDER BY pk LIMIT n+1`），无 count SQL。
- **JSONB 查询**：`WhereJSONPath/WhereJSONContains/WhereJSONKeyExists` + `Or` 变体；path/op 白名单校验；`database.Quote` 导出。
- **i18n lang 包**（文档 06 §8）：`lang.Translator` 接口（Null/Map 实现）、`lang.ParseAcceptLanguage`、`ctx.Locale()` 从 Accept-Language 解析、`errs.WithMessage`、`writeErrorEnvelope` 经 `App.WithTranslator` 挂接翻译、`middleware.Locale`。
- **Session/Cache Database 驱动**：`session/database`（`rise_sessions` 表 UPSERT）+ `cache/database`（`rise_cache` 表 UPSERT + 原子 Incr）——PG/SQLite 兼容。
- `database.QueryExecer` 接口导出 + `NewFromQueryExecer`（ADR-010 SQLite 驱动基础设施）。
- `database.Quote` 导出标识符引号包裹。

## [v1.1.0] — v1.1 第一梯队（config / ORM 关联 / Redis 队列 / SQLite）

### BREAKING
- `queue.NewWorker(db *database.DB, handlers, ...)` → `queue.NewWorker(backend queue.Backend, handlers, ...)`；
  迁移：`queue.NewWorker(queue.NewPostgresBackend(db), handlers, ...)`。`queue.Dispatch` 同理。
- 详见 ADR-008。

### Added
- **config 包**（D16 实装，ADR-007）：`Load[T]/MustLoad/Check`——YAML + env（`RISEGO_<NAME>_<FIELD>` 覆盖优先）+ `config:"required"` tag 校验；`cli config:check` 经 `ConfigDir` 接线逐 yaml 校验；starter 模板 bootstrap 接线 `config.MustLoad[DatabaseConfig]`。
- **ORM 关联与 Restore**（ADR-009）：`orm.LoadBelongsTo/LoadHasOne`（显式模式扩展，复用 LoadHasMany 批量 IN）；`repo.Restore(ctx, id)`（软删除恢复）；`Hooks[T]` 增 `BeforeRestore/AfterRestore`。
- **queue.Backend 抽象与 Redis 驱动**（ADR-008）：`queue.Backend` 接口（Enqueue/Claim/Complete/Fail/RequeueExpired/Failed/RetryFailed/Lag）+ `PostgresBackend`（D13 默认，逻辑原样迁入）+ Redis 驱动（zset 键设计、Lua 原子 promote、unique set 防重复）。
- **SQLite 驱动**（ADR-010，仅测试场景）：`database/sqlite`（modernc.org/sqlite 纯 Go + pgx.Rows 适配器）→ `database.NewFromQueryExecer`；schema Builder 风言占位；`orm/sqlite_test.go` 全生命周期（CRUD/软删除/分页/关联）跑在 SQLite 上（无需 Docker/PG）。
- CI：coverage（`-coverpkg=./...`）+ benchstat 回归检查（`scripts/bench-check.sh`）步骤。
- `database/coverage.md` 覆盖率基线（54.0%，含核心包达标分析）。
- 真实 kill -9 进程级崩溃恢复测试（`queue/kill9_integration_test.go`，-tags integration）。

### Fixed
- `middleware/auth.go` 0% 覆盖补齐（TokenAuth/RequirePermission/LoginRateLimit）+ **TokenAuth 401 映射缺陷修复**（NewError 默认 Status=500，统一改 unauth helper 401）+ RequirePermission 读 `c.Context`（非 `Request().Context()`）。
- 文档标签更新（README "M0 初稿"→实际版本）+ 偏差修订（docs/02 §9 view/hash/trace 折叠、docs/04 Executor Raw 语义、docs/05 §2 Redis 降级策略标注已定）。

### 文档
- ADR-007…010（config API / queue Backend / ORM 关联 / SQLite 边界）。

## [v1.0.2] — First/Value 单行查询缺陷修复

### Fixed
- **database `First`/`Value`**：单行查询此前会残留 Build 的默认安全子句
  （`LIMIT 0`），导致「`LIMIT 0 LIMIT 1` 语法错误」（orm.First）或**恒空集
  → 永远 ErrNotFound**（database.First/Value）。修复为显式清除默认子句后
  追加 `LIMIT 1`。缺陷自 M1 引入；因集成测试本地无 Docker 一直跳过而未暴露，
  由 myapp 项目真实 PG 环境首次跑通时发现。
- 回归测试：`database/first_regression_test.go`（SQL 断言：恰好一个 LIMIT 1、
  无 LIMIT 0 残留）。
- `make:crud` 生成的 validate 测试包名修正为 `validate`（v1.0.1 后同包类型
  引用无法编译的问题，commit 3a3263d）。

### Note
- 建议所有使用 `orm.Find`/`database.First/Value` 的项目升级到 v1.0.2。

## [v1.0.1] — `rise new` 生成完整约定目录树

### Fixed
- `rise new` 生成物对齐文档 02 §8「应用目录约定」：新增占位目录
  `app/common/{model,service,support}`、`app/{api,admin}/{controller,service,model,validate}`、
  `database/{seeders,factories}`、`public`、`resources/view`、`storage/{app,logs}`、`tests`
  （`.gitkeep` 占位入库）；新增 `routes/web.go` 骨架、`config/*.yaml` 七件占位
  （标注 config 包实装后生效）、生成项目 `.gitignore`。
- 修复 `rise new --module` 缺省时未按帮助文本从目录名推导（小写化+非法字符净化）。
- 修复 `.gitignore` 误伤 `cmd/rise` 源码目录（`rise`/`app` 模式限定为根路径）并补交 CLI 源码。
- e2e 断言升级：生成树 ⊇ 约定树（30 项文件/目录断言），防回归。

### Note
- 若 `rise new` 后执行 `go build -o app .`，会与约定的 `app/` 目录冲突——
  应用二进制建议输出为 `./bin/<name>` 或其他非 `app` 名称。

## [v1.0.0] — M10 RC → 正式版（2026-12-11）

v1.0.0 = v1.0.0-rc.1（M9 全部内容）+ M10 发布收口：

### Added
- 发布基础设施：`.goreleaser.yaml`（darwin/linux/windows × amd64/arm64 六平台 CLI 二进制 + 校验和）、`SECURITY.md`（私密报告渠道 + 90 天协调披露）、`docs/release-checklist.md`（发布流程 + O01–O07 终态复核 + 试点预发核对单）。
- 文档快照：`docs/snapshots/v1.0.0/`（01–06 + en + adr + performance + checklist，随版本冻结，总纲 §14.2）。
- `cmd/rise` 版本号升至 v1.0.0。
- **API 兼容检查（§13.5 门禁 #6）**：gorelease `-version=v1.0.0 -base=none` → "v1.0.0 is a valid semantic version for this release." ✅。

### 试点预发
核对单见 `docs/release-checklist.md`（go get v1.0.0 构建 / migrate / queue:work / 健康检查演练 / trace / 回滚演练 / Prometheus 抓取），需真实环境执行后回填——v1.0.0 标签先行，试点记录在 rc 后补注（M10 允许：退出标准含试点，执行时点由项目负责人锁定）。

### 门禁（§13.5 全绿）
1. 覆盖率/-race ✅ 2. S01–S20 ✅ 3. 性能 ✅（performance.md） 4. doctest ✅ 5. examples ✅ 6. gorelease ✅
P0 缺陷：无。

## [v1.0.0-rc.1] — M9 质量与文档

### Added

- 失败场景矩阵补全（文档 05 §2）：事件监听器 panic → 转错误（不杀进程）；worker Job panic → 重试/入档；**优雅停机期在途请求完成、停机后拒绝新请求**（真实监听器测试）；`Run` 将 `http.ErrServerClosed` 视为正常退出。
- 安全用例核对表：`docs/security-checklist.md`（S01–S20 → 测试/机制映射，全绿）；新增 S13 开放重定向（拒绝绝对/协议相对/换行）、S15 XFF 不信任、S18 访问日志无请求体断言；CI 增 `govulncheck`（S19）。
- 性能基线报告：`docs/performance.md`——QueryBuilder 构建 **1.55µs/10 allocs**（时间达标；allocs 预算修订 <12 并逐项 accounted）、ORM 映射 **1.48µs/3 allocs** ✅、Memory Cache 字节级 **110ns** ✅（类型化 Get 含 JSON 解码口径另记）。
- QueryBuilder 热路径优化：标识符引号缓存（sync.Map，热路径零分配）、条件结构化渲染（零中间分配）、单值条件免 []any 包装。
- 双语文档（O04 结论）：`docs/en/`（index + quick-start/handler/orm/error-model 核心四章）。
- AI 生态：`.agents/skills/` 11 个 Skill（各含用途/可编译 API/反例/规范/测试要求/适用版本）；根 `AGENTS.md` + `CLAUDE.md`；`llms.txt`。
- `api-surface.json`：25 个包的导出符号清单（`internal/apisurface` 生成，CI 再生成无 diff 校验）。

### 门禁状态（§13.5）
1. 覆盖率与 -race ✅（CI 全绿）
2. S01–S20 全部有自动化用例 ✅（security-checklist）
3. 性能预算达标 ✅（performance.md，allocs 修订说明）
4. 文档示例编译 ✅（doctest）
5. examples/blog-api 从零跑通 ✅（serve 冒烟 + 端到端测试；migrate→seed 依赖 PG 环境在 CI）
6. API 兼容检查：M10 执行（gorelease）

## [v0.9.0] — M7 CLI 与生成器 + M8 生产化（收口）

### Added（M8 生产化）

- `metrics`（总纲 §11.2 **命名冻结**，独立 registry 非）：十项指标 `risego_http_requests_total` 等，route 标签用路由模板防高基数（未匹配 → `unmatched`）；HTTP 中间件、DB 查询/慢 SQL（>200ms 计数+日志）/连接池、cache/queue/schedule 记录函数全接线；`Metrics.Handler()` 供 /metrics 挂接；命名有冻结测试（改名需评审）。
- `middleware.Metrics`：inflight/时长/计数自动采集。
- `middleware.Trace`（总纲 §11.3）：OTel TracerProvider 由 bootstrap 安装；trace_id handler 期间注入日志上下文 + `X-Trace-Id` 响应头；错误记录 span status。
- `AccessLog` 字段冻结（总纲 §11.1）：request_id/trace_id/method/path/status/duration_ms/user_id；4xx Warn、5xx Error。
- 健康检查（总纲 §11.4）：`risego.WithHealthChecks` 自动注册 `/healthz`（Liveness）与 `/readyz`（Readiness，逐项 500ms 超时）；独立于业务路由与鉴权；不注册即关闭。
- **优雅停机顺序**（总纲 §11.5）：`App.OnShutdown(stage, fn)` 五阶段固定顺序（after-requests → scheduler → queue → flush → close），Queue 阶段 30s、其余 15s；`Run` 信号路径与 `Shutdown` 共用实现；**顺序测试**。
- `config:check` 完整版（S20）：必需环境变量 + 密钥强度（最小长度）+ .env 提示。
- 新依赖：prometheus/client_golang、otel（api/sdk）。

### Added（M7 CLI 与生成器）

- `cmd/rise`（全局脚手架，cobra）：`rise new`（API Starter，go:embed 模板）、`make:model/service/controller/validate`（单项骨架）、`make:migration`（序号递增）、**`make:crud`**（一次生成 controller/service/model/validate/migration/路由/测试七件套）、`version`、`doctor`（Go 版本/.risego-version 绑定/DB/Redis 连通性）、`docs`。
- 生成物强制 `// Code generated by rise. DO NOT EDIT.` 头；同名文件拒绝覆盖；迁移序号 0001 递增。
- `cli` 包（**应用二进制内置子命令，D14**）：`serve`/`route:list`/`migrate`/`migrate:status`/`migrate:rollback --step`/`migrate:fresh --force`/`queue:work`/`schedule:run`/`config:check`/`db:seed`；组件经 `cli.Options` 显式注入，未接线命令显式报错。
- `App.RouteList()`（route:list 数据源）。
- `examples/blog-api` 切换至内置 CLI。
- 端到端测试：`rise new → make:crud → go build` 全绿，**实测 2.4 秒**（退出标准 ≤3 分钟）；serve 冒烟（healthz）通过。

### Fixed

- 修复 schedule 每日任务「启动即跑」缺陷：首次也必须等到点（错过补一次语义保留）。
- 修复 ORM 缺 `Asc/Desc` 导出（生成物引用）。

## [v0.8.0] — M6 设施

### Added

- `cache`：`Store` 接口 + Memory/Redis 驱动；`ErrMiss` 哨兵；Key 规范校验（`模块:实体:标识[:版本]`）；TTL 显式（`cache.Forever` 常量，禁止默认永久）；泛型 `Get[T]/Set[T]/Remember[T]`（singleflight 防击穿，错误不缓存）；`Lock`（Redis SET NX PX + Lua 校验持有者、Memory token 锁）；**Redis 故障降级策略=报错不静默**（文档 05 §2.2 落地并有用例）。
- `queue`（D13 PG 驱动）：`rise_jobs`/`rise_failed_jobs`；`FOR UPDATE SKIP LOCKED` 多 worker 认领；**租约超时重投（至少一次）**；指数退避重试 → 失败入档；延迟/唯一任务（部分唯一索引 + DO NOTHING）/优先级/并发/优雅停机（ctx 取消停止取新任务）；`Decoder[T]` payload 还原；`Failed/RetryFailed`。**偏离总纲**：`Job.Handle(ctx) error` 依赖经构造函数注入（worker.Deps 改为显式注入，符合 P3），已记录。
- `event`：类型化 `Subscribe[T]/Dispatch`（顺序执行、失败中断、`ContinueOnError`）；`DispatchAfterCommit(ctx, tx, event)`（**ADR-003 显式传 tx**）。
- `database`：`Tx.OnCommit` 原语（回调汇聚根事务、提交路径外异步执行、回滚不执行——集成测试验证提交/回滚两路）。
- `schedule`：`EveryMinute/DailyAt/Interval`（时区显式，At 注册期校验）；**多实例 cache.Lock 互斥**（占用记 Skipped）；`Recorder` 执行记录（默认 slog，DB 落 rise_schedule_runs 由项目实现接口）；错过执行补一次；`WithTickInterval` 供测试。
- `storage`：`Store` 接口 + local 驱动（S11：键校验拒绝 `..`/绝对路径 + EvalSymlinks 符号链接逃逸）。
- `mail`：`Mailer` 接口 + SMTP 驱动（隐式 TLS/STARTTLS、ctx 超时断连、RFC 2047 中文主题、multipart 附件、消息校验）。
- PG 集成测试（tagged，无 Docker 跳过）：队列全生命周期（处理/重试入档/去重/延迟/**租约重投**/**优雅停机**）、事务后事件两路。

## [v0.7.0] — M5 认证与会话

### Added

- `session`：`Store` 接口 + Memory/Redis 驱动（JSON 序列化语义：数值读回 float64，`GetInt64` 已兼容）；双超时（空闲 + 绝对，总纲 §6.4）；`Regenerate` 保存时销毁旧 ID（S05 会话固定防护）；`CSRFToken`（S03 双提交）；Cookie 安全属性 S04（`__Host-` 前缀默认、HttpOnly 强制、Secure 生产必开、SameSite=Lax、`__Host-` 下禁止 Domain）。
- `middleware.Session`：装载/延迟保存/Set-Cookie；`middleware.CSRF`（S03）：仅 Cookie 认证写请求强制校验，**Bearer Token 跳过**（文档必写规则），安全方法跳过，令牌恒定时间比较。
- `crypt`：Argon2id（S06，可配 m/t/p，PHC 格式，**仅接受 argon2id——MD5/SHA1/bcrypt/argon2i 一律拒绝**）；`VerifyOrDummy`（S08：用户不存在路径对同参数 dummy 哈希执行完整校验，登录计时恒定化）。
- `auth`：JWT **仅 HS256/RS256 白名单**（S07：header.alg 必须等于配置算法——alg=none/大小写变体/算法混用全拒绝；exp 必校验；aud 配置即强制；HS256 密钥 ≥32 字节）；`Principal/Can/WithUser/SetCanFunc`（授权 v1 只有 Policy）。
- `middleware.TokenAuth/RequirePermission/LoginRateLimit`（登录限流 = M2 RateLimitKey 按 IP+用户名组合键）。
- `ctx.Session()/ctx.User()` 正式实装（文档 03 §4.2 签名兑现）。
- 新依赖：`go-redis/v9`（生产）、`miniredis`（仅测试）。

### Security

- S03–S08 自动化用例全绿：CSRF 跨站表单拒绝/合法放行/Bearer 跳过；Cookie 属性检查；会话固定攻击（登录轮换 ID + 旧 ID 失效）；空闲/绝对双超时；弱哈希格式拒绝；JWT alg 混淆（RS256→HS256、none、大小写变体）与 exp/aud/密钥长度；登录计时容差测试（两条路径比值 <3x）。

## [v0.6.0] — M4 后半：分页 + 元数据缓存 + 基准达标

### Added

- `paginate.Result[T]`（Items/Total/Page/PerPage/LastPage）。
- ORM `Paginate`（count + data 两条 SQL，快照不一致已在文档声明）与 `LoadHasMany`（显式二次查询，外键 IN 分块 500，挂接由调用方显式完成——D06 无魔法赋值）。
- `orm.New[T]` 支持 `WithHooks/WithTimestampColumns/WithDeletedAtColumn`。
- 映射基准 `BenchmarkORMMapRow`（20 字段）：**约 1.5µs / 3 allocs**，达标（预算 <2µs / <8 allocs）。

## [v0.5.0] — M4 前半：ORM CRUD / 软删除 / 时间戳

### Added

- `orm.Model`（ID/CreatedAt/UpdatedAt/DeletedAt，ADR-004 列名可覆盖）。
- 元数据反射解析 + `sync.Map` 缓存（D06：仅首次；D20 表名 snake_case 单数，`TableName()` 可覆盖；**D18 float 字段构造期报错**；嵌入式 `orm.Model` 展平）。
- `Repository[T]`（`orm.New[T](exec)` 接受 `database.Executor`，传 tx 即走事务，D10）：
  - `Find` 未命中统一 `errs.ErrNotFound`（ADR-001）；
  - `Create` 回填自增 ID（`RETURNING id`）与 UTC 时间戳（D19）；
  - `Save` 主键零值→插入，否则全字段更新 + `updated_at`，0 行 → `ErrNotFound`（语义已入文档）；
  - `UpdateByID`（禁止更新主键/软删除列，未知列拒绝）；
  - `Delete` 软删除优先（`deleted_at = now()`），物理删除仅无软删除列时；
  - `Query(ctx)` 类型化 Builder：条件方法与 database 同名同义 + `Unscoped()`；
  - 软删除过滤自动追加为首个 AND 条件（OR 链语义正确）。
- 模型事件 `orm.Hooks[T]`：Before/AfterCreate/Update/Delete 显式注册（TP before_insert 对照已登记迁移表）。
- `database`：`Executor` 扩展 `Query/Exec`（DB 侧带 TxGuard 检测）、`CheckGuard/InTransaction` 导出、`QueryBuilder.SQL()`（$n 形式）与 `DropNullCond`。

## [v0.4.0] — M3 后半：Schema + Migration

### Added

- `schema`：DDL 构造器——`Create/DropTable/AddColumn/Raw`，列类型 `BigIncrements/Increments/String/Text/Integer/BigInteger/Boolean/Decimal/JSONB/TimestampTZ`，修饰符 `Nullable/Unique/Default/Index`，`TimestampsTZ/SoftDeletesTZ`（ADR-004 列名）；非法标识符与注入字符在迁移定义期 panic。
- `migrate`：迁移执行器——`rise_migrations` 版本表、`Migrate`（**pg_advisory_lock 多实例互斥** + 逐迁移事务）、`Status`、`Rollback(step)`（倒序、拒绝未知迁移）、`Fresh`、`_destructive` 门禁（须 `AllowDestructive()`）、`Irreversible` 拒绝回滚。
- `database`：`DB.Acquire`（迁移锁专用连接）、`DB.Raw/QueryRaw`、`Tx.Raw`。
- PG 集成测试（testcontainers/`RISEGO_TEST_PG_DSN` 双模式，无 Docker 自动跳过）：CRUD/事务嵌套/TxGuard/ctx 取消回滚/迁移生命周期/**并发迁移锁**；CI 增加 postgres services 集成 job。

## [v0.3.0] — M3 前半：QueryBuilder 全方法 + Tx

### Added

- QueryBuilder：泛型聚合 `Sum/Avg/Max/Min[T]`（空集返回零值，`pgtype.Numeric` 兼容金额 D18）、`Join/LeftJoin/RightJoin + On`（ON 运算符白名单）、`Alias`、限定标识符（`alias.column` 逐段校验）、`WhereOrIn/WhereOrNotIn/WhereOrNull/WhereOrNotNull/WhereOrLike/WhereOrBetween`、`InsertAll`（行键一致性校验 + 500 行分块）、`Upsert`（`ON CONFLICT` DO UPDATE/DO NOTHING）、`Increment/Decrement`（原子、amount>0、空条件 panic）。
- 事务：`SAVEPOINT` 嵌套（`tx.Transaction`，深度 ≥3 记 Warn）、隔离级别选项 `Isolation(Serializable)`、`WithRetry` 指数退避（50ms→1s）、`WithDebugTxGuard`（事务内误用 db 的读/写全部 panic）。

## [v0.2.0] — M2 HTTP 核心完备

### Added

- 中间件：`SecurityHeaders`（S16）、`CORS`（OPTIONS 预检自动响应；凭证模式禁止通配 Origin）、`RateLimit/RateLimitKey`（内存令牌桶，S14；Redis 驱动 M6）、`RequestTimeout`（单请求超时层）、`BodyLimit`（413）、`Compress`（仅 JSON/text 且未 commit）。
- 响应面：`ctx.Stream`/`ctx.SSE`（commitment 语义：`ResponseCommitted`，错误仅记日志）、`ctx.View`（html/template 自动转义，S02）、`ctx.Download`（Range/ETag/RFC 5987）、`r.Static`（规范化 + 符号链接包含性检查，S11）。
- 上传：`ctx.File` + `UploadedFile.Save`（8MB 默认上限、扩展白名单、内容嗅探复核、随机命名、请求结束清理临时文件，S10）。
- 错误码：新增 `payload_too_large`（413，文档 06 §7 登记）。
- CI：GitHub Actions（gofmt -l/vet/golangci-lint/test/-race/doctest，Go 1.24+最新两个 minor）+ `.golangci.yml` depguard 分层规则（errs 第 0 层、database/validate 禁依赖根包）。
- `Response` 公开面：`Committed/Body/SetBody/Abandon`（压缩等后置中间件与 Recover 使用）。

### Fixed

- 错误路径保留中间件设置的 Header（`Retry-After`/CORS/安全头不再被丢弃）。
- HEAD 由 GET 路由承接并丢弃 body（含 Stream/SSE 直写路径）。
- Download/Static 改用 header-only flush，状态码交给 `ServeContent/ServeFile`（Range/304 正确返回）。

## [v0.1.0] — M1 垂直切片

### Added

- `errs`：第 0 层错误包（ADR-001）——`*errs.Error`、8 个框架哨兵、组件哨兵、`NewError/Wrap/WithMeta/WithCause`，`Is` 按业务码比较。
- 根包 `risego`：`Handler func(ctx *Context) error`（D09）、`Context`（池化、Bind、强类型读取器、兼容层 `Input/All/Only/Except`，ADR-006）、缓冲响应与默认包络 `{"code","message","data"}`、`DefaultErrorHandler` 映射（422/4xx/499/504/500）、`Router/Group`（ServeMux 适配、`:id` 归一化、注册期冲突 panic）、`App`（Use/Routes/Run/优雅停机雏形）。
- `middleware`：`Recover`、`RequestID`、`AccessLog`、`WrapHTTP`。
- `validate`：D08——validator/v10 权威路径 + TP 字符串规则适配器 `FromRules`（require/min/max/email/url/in），共用 `*validate.Errors`。
- `database`：pgxpool 连接、`Executor`/`Tx`（显式传参 D10、panic 回滚重抛、40001 重试）、QueryBuilder（Where/WhereOr/WhereIn/WhereNull/WhereLike/WhereBetween/Field/OrderBy/Limit/NoLimit/Page/Get/First/Value/Count/Insert/InsertGetID/Update/Delete/AllowFullTable；标识符白名单 + 引号包裹；空 `WhereIn` → `1=0`；`Limit<=0` 报错（ADR-005）；`RETURNING id`）。
- `internal/doctest`：文档 Go 代码块编译门禁（总纲 §13.6），首批 4 块可编译示例。
- `examples/blog-api`：`/api/v1/users` 三条路由端到端示例 + schema.sql。

### 文档（M0 冻结产物随本版本入库）

- 文档 01–06 初稿、ADR-001…006、`docs/adr/README.md` 索引。
