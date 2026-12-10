# Changelog

本项目遵循 SemVer；v0.x 期间 minor 允许破坏性变更，需在此标注 `BREAKING` 与迁移说明。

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
