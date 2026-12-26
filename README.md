# RiseGo Framework

> A ThinkPHP-inspired Go Web Framework

具备 ThinkPHP 5.1 风格语法与显式依赖注入的高工程标准 Go 全栈框架（面向商业应用的 Web/API 服务）。

- 模块路径：`github.com/baibanser/risego/v2`
- 最低 Go 版本：**1.27**（坚持 1.27，不承诺更低版本；CI 以 `GOTOOLCHAIN=local` 固定验证 1.27.x，版本调整仅在 minor 评审显式决策）· PostgreSQL 18 验证矩阵（pgx/v5；v2.0.1 起支持范围收窄为 PostgreSQL 18）· Redis（可选）
- 许可证：MIT
- 采用与验证：真实用户测试/项目采用记录见 [docs/adopters.md](docs/adopters.md)（当前 0 条，待验证；不将目标表述为已达成）
- 当前版本：**v2.1.2（基于 v2.1.1 的复审治理与数据层专项治理：ADR-098/099，`.env` 运行时显式加载、应用 AI 资产与 CLI `--json` 门禁对齐、迁移双向 checksum 与先规划后执行、写路径 fail-closed、JSONPath 类型化、缓存锁命名空间隔离与观测/Schema 收口；详见 `CHANGELOG.md` 升级说明）**：`minimal` 默认模板/多模块闭环/Quick Start 完整 CRUD+分页；路由选项/资源 PATCH/验证 `tp` 兼容层与实例验证器；ORM 关联推荐路径/查询辅助/严格范围默认；Session/Cookie 安全与便利 API；模板 L2/分页；CLI `make:resource/command/middleware`；AI 任务集 T01–T15 与受控盲测首轮 15/20=75%、r3 受控盲测 19/20=95% 达 ≥90% 目标（受控盲测口径，非独立容器/OS 账户强隔离）；公开导出 API 相对 v1.8.2 为 major BREAKING（0 移除/17 签名变更，ADR-092 放行）；
  v1.7.23（替代发布 v1.7.22：第二轮复审整改与 CRUD 生成器增强 + CI lint/mkdocs/测试稳定性/覆盖率门禁/服务镜像源修复，ADR-053–057）：复核/复审整改涵盖行锁与分页顺序、Count 子查询、游标选列校验、调度优雅排空、热路径与性能治理、多租户/ORM 写路径边界、Schema 索引默认命名与 63 字节截断、`ScopeWhere` 写路径守卫、空分组报错、Queue OTel 快路径与 4xx 默认错误日志 Info；`make:crud --field` 扩展 decimal/uuid/time/jsonb、软删除部分唯一索引、外键 `ref=table.col` 与 `belongs=Struct`（BelongsTo）生成；`api-surface.json` 相对 v1.7.19 新增 8 个符号、0 移除/0 签名变更；
  v1.7.22（未完成发布，标签保留不移动）：CI 服务容器拉取 `public.ecr.aws` postgres/redis 镜像触发 `Data limit exceeded`，已由 v1.7.23 替代；
  v1.7.21（未完成发布，标签保留不移动）：CI `--short` 查询超时测试偶发失败与分项覆盖率门禁（crypt/orm/migrate/idempotency 低于基线）失败，已由 v1.7.22 替代；
  v1.7.20（未完成发布，标签保留不移动）：CI `golangci-lint`（staticcheck SA1019）、`mkdocs build --strict`（docs/04 内联代码解析）与 OIDC 测试样本偶发失败，已由 v1.7.21 替代；
  v1.7.19（替代发布 v1.7.18：评审整改、ORM 写建模、多租户与治理收尾 + CI lint/mkdocs 修复，ADR-041–052）；
  v1.7.18（未完成发布，标签保留不移动）：发布门禁因 CI lint 与 mkdocs 严格链接失败，已由 v1.7.19 替代；
  v1.7.17（CI MinIO 源码安装修复）：CI 真实 S3 集成改用固定版本的 AGPL MinIO 源码安装，绕开下载源 410/403 与商业 license 限制；
  v1.7.16（CI MinIO 下载源修复、公开只读 API 与 OpenAPI 安全声明）：blog-api 开放博客列表/详情只读接口，OpenAPI `security` 输出改为标准对象数组并支持操作级显式关闭；
  v1.7.15（能力缺口整改与第二轮复审修复，ADR-038/ADR-039）：Starter 日志/Otel 装配、队列指标语义与 `RunOnce --once`、调度 Cron/槽位游标/去重与 pgrecorder、ORM 批量钩子/预加载/多对多/decimal、Session Flash、Cache 抖动与观测、OpenAPI Document、插件依赖排序、存储上限/权限、邮件重试策略、Skills 扩至 16 个；复审修复 Flash 并发/CAS、ORM NULL/Valuer、Cron 边界与任务名、队列认领/RunOnce、SMTP 阶段重试、Starter auth 配置、OpenAPI 校验、memory Session 性能与文档漂移；
  v1.7.10（PostgreSQL 单库收口，ADR-035，历史兼容例外）：移除 MySQL/SQLite 适配器与 `database.Dialect`/`Dialecter` 等方言抽象，依赖移除 `go-sql-driver/mysql`/`modernc.org/sqlite`；测试改为隔离 schema 的本地 PostgreSQL（`-short` 跳过），CI 移除 MySQL service；修复 ORM PostgreSQL `uuid` 列映射与 `session/database.SaveVersion` 参数编号；文档改为 PostgreSQL 单库契约；
  v1.7.9（评审整改与安全加固，ADR-034）：修复校验消息、`readyz`/停机 hook 稳定性、内存锁、Argon2 边界、Redis 队列 trace 与 `cache/database Set(Forever)`；数据层默认连接池 20/2/30m、显式查询超时/启动重试；迁移 checksum/预构建/锁超时；OIDC HTTPS/JWKS 冷缺/state 辅助；API 语义签名门禁；Release 依赖 `verify`+`security`；ORM 分页上限 100；脚手架共享 `requireAuth` 与文档一致性；
  v1.7.8（CI 修复：Cosign bundle 签名与 GolangCI 告警清零）：修复 Release 签名配置与 lint 告警，行为/API 同 v1.7.7；
  v1.7.7（企业级加固：阻断缺陷清零、数据层/体验修复与阶段 2 能力）：中间件链逐层错误映射与观测最终状态码、CSRF 私有验证标记、嵌套事务 panic 回滚、SQLite/MySQL 事务错误分类、非 pgx Ping/Close、Redis 锁 TTL、内存缓存并发、PG 空队列 Lag、脚手架配置严格化与 CRUD 204、`(*Context).ServeHTTP` 直写（ADR-031）；剩余 P2/P3 修复（ORM 更新/元数据/关联、InsertAll/错误模型/绑定、慢查询阈值、队列元数据原子重投、Session 冲突明确错误等，ADR-032）；阶段 2 能力：`audit` 审计、`auth/oidc`、`auth/mfa`、`openapi`、traceparent 传播、队列失败运维 CLI/Lag 采集、`METRICS_TOKEN`、供应链 SBOM/签名与治理文件（ADR-033）；
  v1.7.5（生命周期、ORM/DB 边界与工程化）：`RunContext`/`WithListener` 与停机总预算统一、ORM 观测边界与跨方言错误映射、SQLite/MySQL 适配器配置、可选 metrics 周期采集器、config 严格解析与嵌套 env/时长、starter 安全默认接线与 `bootstrap.New` 返回 error、`migrate:status` 输出可捕获（ADR-030）；
  v1.7.4（性能、可观测性与错误映射统一）：校验去全局锁、中间件链与路由索引预编译、404/405 固定标签、限流器分片与 Redis O(1)、SQL 列排序/动态分块/慢查询日志、队列与调度优化、Session LastSeen 节流与 Cookie 去重、错误映射前移（ADR-029）；
  v1.7.3（安全基线：传输/认证/输入加固）：真实请求体与上传上限之外的安全基线——`ServerConfig`/安全头/CORS 白名单、双层登录限流、JWT nbf/leeway/kid 轮换/jti 吊销、Argon2 参数边界、CSRF/Session/readyz 加固、上传/静态/SMTP 加固（ADR-028）；
  v1.7.2（正确性修复、请求体上限与游标查询扩展）：`Fresh` 单次迁移锁、Redis 队列全局 seq ID、`CursorPaginate` 保留 Builder 过滤条件、占位符构建期渲染与 `jsonb_exists`、Session 并发冲突合并重试、`WithMaxUpload` 统一请求体上限（默认 8MB，超限 413）（ADR-027）；
  v1.7.1（查询接口去 pgx 与剩余审计项闭环）：公开查询接口统一返回 `database.Rows/Result`（BREAKING，ADR-026）、真实 Redis 集成门禁、OnCommit 自动排空（Shutdown/DB.Close）、Plugin 弱引用状态清理、config:check 输出明确化；
  v1.7.0（架构加固与观测边界）：实例级 Auth `Policy`、ORM Hooks 并发安全/文件拆分、Database 内部 `Rows/Result` 适配层、`ShutdownConfig` 总预算与 OnCommit 有界执行器、Session 可选 CAS/版本接口、Plugin/Config 契约完善、Queue Lease Renewal、Schedule/SMTP 修复（ADR-025）；
  v1.6.1（可靠性修复与队列租约所有权）：队列 Fencing/原子化与租约尝试次数、Cache.Remember 隔离、Memory 过期竞态、Storage `os.Root` 符号链接边界、JWT NumericDate、Worker/Config/CLI/View 加固（ADR-024）；
  v1.6.0（模板系统与核心架构加固）：`view` 包与 ThinkPHP 风格模板
  语法层（语法 / 布局继承 / 过滤器 / `Globals` / 开发错误页 / `view:check`·`view:list`，
  ADR-022/023）、Starter 子目录模板约定、App 生命周期 / 事务回调 / Session / Queue
  加固；
  v1.5.0：生态基础（`plugin` 契约 ADR-021、`storage/s3` 独立模块、Skills 门禁）；
  v1.4.0：DX / ORM / DispatchTx Outbox / 方言集中 / 可观测性（ADR-016~020）；
  v1.3.4：稳定性收官；v1.3.3：SEC-001~004；v1.2.0：MySQL 方言（ADR-012）；
  v1.1.0：config 包（D16）、queue.Backend 抽象

```bash
# 1. 安装脚手架 CLI
go install github.com/baibanser/risego/v2/cmd/rise@v2.1.2

# 2. 生成项目（默认 minimal 核心层；--template api 为生产设施，web|admin 含页面）
rise new myapp --module github.com/you/myapp
cd myapp

# 3. 本地开发可指向框架源码（发布后无需此步）
go mod edit -replace github.com/baibanser/risego/v2=/path/to/risego
go mod tidy

# 4. 启动（内置子命令，无需写任何命令行代码）
go run . serve
curl http://localhost:8080/api/v1/healthz   # {"code":"ok","data":{"status":"up"}}
```

生成 CRUD 七件套（controller/service/model/validate/migration/routes/测试）：

```bash
rise make:module billing   # 可选：先创建标准模块骨架 app/billing/{controller,service,model,validate,routes}
rise make:resource User    # 资源 CRUD 主入口（make:crud 为兼容别名）；e2e_rise_test.go 断言生成到构建 ≤3 分钟
rise make:resource Order --field "title:string:64,price:decimal:12:2:default=0.00,payload:jsonb,user_id:bigint:ref=user.id:belongs=User,active:bool"  # 自定义字段规格（支持 decimal/uuid/time/jsonb；:ref/:belongs 生成外键与 BelongsTo，目标模型 User 须先生成到同一 model 包；:unique 生成软删除部分唯一索引）
rise make:resource Invoice --dir billing   # 生成到 app/billing/...（含 app/billing/routes/invoice.go）
rise make:resource Prototype --dir api --auth=none   # 仅本地原型：路由不接收认证包装且带 //rise:auth=none 标记，doctor --security 告警
rise make:resource LegacyInvoice --dir billing --timestamps=tp51   # TP5.1 时间戳列（create_time/update_time/delete_time）
rise make:command sync     # app/command/sync.go + commands.All()（Starter 经 cli.Options.Commands 注册）
rise make:middleware Audit # app/http/middleware/audit.go（func(next risego.Handler) risego.Handler）
go run . migrate           # 建表（advisory lock 互斥）
go run . route:list        # 查看路由表
```

`make:module` 创建标准模块骨架并自动维护 `app/<module>/module.go` 与 `bootstrap/modules_gen.go`，不修改 `bootstrap/app.go`/根 `routes`；`make:module` 与 `make:resource` 可任意顺序，已由 rise 生成的模块骨架文件幂等跳过/补齐，用户手写文件仍 conflict 拒绝覆盖；模块路由由 `bootstrap/modules_gen.go` 显式传入认证包装（完整 alias 接线片段见生成的 `app/<module>/routes/<table>.go` 顶部注释与模块 README，starter 根包装为 `rootroutes.RequireAuth`）。`make:resource` 为文档推荐主入口，`make:crud` 保留为兼容别名；`--auth` 默认 `required`，显式 `--auth=none` 仅限本地学习/原型（生成文件头带 `//rise:auth=none` 标记，`rise doctor --security` 扫描告警，禁止生产默认推荐）；`--timestamps=laravel|tp51` 默认 `laravel`，`tp51` 生成匹配时间戳列与仓储选项。单项 `make:model/service/controller/validate` 生成独立可编译最小骨架；`make:command` 生成 `app/command/<name>.go` 并维护 `app/command/commands.go` 的 `commands.All()` 标记区（Starter `bootstrap.Execute` 通过 `cli.Options.Commands` 显式注册）；`make:middleware` 生成 `app/http/middleware/<name>.go`。生成器不修改 `bootstrap/app.go`/根 routes，冲突/标记区损坏整体回滚；`doctor` 校验模块注册表与 `app/<module>/module.go` 一致性并保留模板版本检查。模块配置约定为 `config/<module>.yaml` + `RISEGO_<MODULE大写>_<Go字段名大写>` 覆盖（由 bootstrap 显式 `config.Load[ModuleConfig](moduleDir)`，与全局配置不隐式合并）；`make:module`/`make:resource` 为新模块生成该配置的注释占位（不覆盖已有配置文件），跨模块生成同一默认路由路径 `/api/v1/<table>` 会在写入前返回 `conflict`。Starter 自动生成 `bootstrap/module_boundary_test.go` 校验跨模块与模块内依赖方向；`examples/multi-module` 提供内存默认 + `NewWithDB` ORM/PostgreSQL 双后端与 `-tags integration` 示例测试（`go test -tags integration ./examples/multi-module/...`）。边界与配置详见 `docs/02-总体架构设计规范.md` §8/§10、`docs/quickstart.md`。

生成项目自带面向应用开发的 `AGENTS.md`（`CLAUDE.md` 同步引用）与 16 个编译验证的 `.agents/skills/`（无框架维护规则污染），升级框架后运行 `rise ai:sync` 即可刷新技能；CLI 支持 `rise doctor --json`、`rise new --json`、`make:* --json` 与应用内 `route:list --json` 供 AI 工具直接读取结构化结果。

从空项目到完整 CRUD + 分页的 5 步流程（`rise new` → `make:resource` → `migrate` → `serve` → HTTP CRUD）、默认路径与进阶/逃生口边界见 [docs/quickstart.md](docs/quickstart.md) §1；`--auth=none` 仅限本地原型且 `doctor --security` 告警。

Starter 模板（三层入门见 [快速开始](docs/quickstart.md)）：
- `minimal`（默认，核心层入门）：仅生成 `config/database.yaml` 与最小 `.env.example`（`RISEGO_DATABASE_DSN` 启用数据库，`RISEGO_APP_ADDR` 可选）/数据库（默认严格读取范围：未声明 `Limit/Page/NoLimit` 构建期报错，显式 `NoLimit()` 放行）/基础中间件/healthz + 模块边界测试；不生成 auth/cache/log/queue/session/app 配置，不含生产设施；各层导入/初始化/配置/关闭约定见 `docs/architecture-boundaries.md` §2.1（ADR-087）。
- `api`（进阶层，生产设施）：OTEL/Trace、Metrics、Session/Redis、TokenAuth、CSRF、RateLimit/Metrics 等。
- `web`（`view` 子目录页面模板 + `public/assets` + `view` 包渲染）/ `admin`（web + `/admin` 页面骨架；登录与鉴权按业务接入 `auth`、`auth/rbac`，不随 Starter 生成）。

应用二进制内置子命令（D14，由 `cli.Execute` 提供）：

```text
serve / route:list / migrate / migrate:status / migrate:rollback --step=1
migrate:fresh --force / queue:work / schedule:run / config:check / db:seed
view:check [--dump] / view:list [--tree]
```

---

## HTTP 核心

### 路由与分组

路由基于 Go 标准库 `ServeMux` 模式（该特性需 Go 1.22+；受支持工具链最低 Go 1.27），参数语法 `{id}`（`:id` 自动归一化），冲突在**注册期** panic：

```text
app.Routes(func(r *risego.Router) {
	r.Get("/healthz", healthz)
	r.Static("/assets", "./public")

	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(middleware.TokenAuth(issuer))         // 分组中间件（认证用 TokenAuth，issuer 由 bootstrap 注入）
		g.Get("/users", ctrl.Index)
		g.Get("/users/{id}", ctrl.Show)             // ctx.ParamInt64E("id")
		g.Post("/users", ctrl.Create)
		g.Delete("/users/{id}", ctrl.Destroy)
	})
})
```

### Handler 唯一形态与缓冲响应（D09）

```text
type Handler func(ctx *risego.Context) error
```

- 响应**先缓冲后写出**：中间件可改写最终状态码/Header，错误可覆盖成功响应。
- handler 返回非 nil error → 缓冲响应丢弃，交由错误映射（见下文）。
- 流式例外：`ctx.Stream` / `ctx.SSE` 立即 commit，此后 error 仅记日志。

```text
func (c *UserController) Show(ctx *risego.Context) error {
	id, err := ctx.ParamInt64E("id")
	if err != nil {
		return err // invalid_argument → 422
	}
	u, err := c.svc.Find(ctx, id)
	if err != nil {
		return err // errs.ErrNotFound → 404 包络
	}
	return ctx.Success("操作成功", toDTO(u))
}
```

响应方法：`JSON`（裸 JSON）/ `Success` / `Created`（201）/ `NoContent`（204）/
`Error` / `Redirect`（S13：拒绝绝对地址）/ `View` / `Download`（Range/ETag）/
`Stream` / `SSE`。默认包络 `{"code":"ok","message":"…","data":…}`，
可经 `WithEncoder` 自定义。

### 中间件

```text
app.Use(
	middleware.Recover(),                                // panic → 500 包络
	middleware.RequestID(),                              // X-Request-Id
	middleware.AccessLog(slog.Default()),                // 访问日志（4xx Warn/5xx Error）
	middleware.SecurityHeaders(),                        // S16 安全头
	middleware.CORS(middleware.CORSOptions{AllowOrigins: []string{"https://app.example.com"}}),
	middleware.RateLimit(100, time.Minute),              // 令牌桶（S14）
	middleware.RequestTimeout(10*time.Second),           // 单请求超时 → 504
	middleware.BodyLimit(8<<20),                         // 请求体上限 → 413
	middleware.Compress(),                               // gzip（仅 JSON/text，未 commit）
	middleware.Trace(),                                  // OTel trace_id → X-Trace-Id
)
```

与 `net/http` 互操作：`middleware.WrapHTTP(h http.Handler)`；handler 内直写标准库处理器（如 `/metrics`、pprof）可用 `ctx.ServeHTTP(h)`（保留缓冲 Header 并同步观测状态码）。

### 请求绑定与验证（D08）

```text
type CreateUserRequest struct {
	Username string `json:"username" validate:"required,min=3,max=32"`
	Email    string `json:"email"    validate:"required,email"`
}

func (c *UserController) Create(ctx *risego.Context) error {
	var req CreateUserRequest
	if err := ctx.Bind(&req); err != nil {
		return err // *validate.Errors → 422，字段明细在 data
	}
	return ctx.Created("创建成功", req)
}
```

- 来源按 `Content-Type` 决定**单一来源**（JSON/表单/query），无多来源合并。
- 强类型读取器：`Query/QueryInt/QueryInt64`、`Param/ParamInt64/ParamInt64E/ParamUUID`、
  `Post/PostInt64/PostInt64E`、`Header/Cookie`、`File`（上传）。
- TP 兼容层（不推荐新代码）：`ctx.Input/All/Only/Except`；
  字符串规则适配推荐 `validate.FromRulesE(map[string]string{"username": "require|min:3"})`（显式处理返回错误；旧 `validate.FromRules` 保留兼容，遇错 panic）。
- 实例验证（RG20-028）：`validate.New(validate.WithRule("unique", fn), validate.WithMessages(...))` 构造不可变实例验证器（无全局注册表）；`risego.WithValidator(v)` 使 `ctx.Bind` 优先使用注入实例（未配置/nil 回退默认）；`unique`/`requireCallback` 由应用层闭包注入，不进入 `validate` 包对 `database`/`orm` 的依赖。

---

## 错误处理

全框架唯一错误类型在独立包 `errs`（第 0 层），所有组件共用：

```text
return errs.ErrNotFound                                        // 哨兵，404
return errs.Wrap(err, "order.already_paid", "订单已支付")       // 业务码 + cause 仅日志可见
return errs.NewError("wallet.insufficient_balance", "余额不足", errs.WithStatus(409))
```

- 业务码 `<module>.<reason>`，小写点分隔，与 HTTP 状态码解耦。
- `errors.Is(err, errs.ErrConflict)` 按 Code 判定；生产响应**永不**泄漏
  SQL/堆栈/内部错误文本（S17）。
- 映射：`*validate.Errors`→422（字段明细在 data）、`*errs.Error`→其
  Code/Status、`context.Canceled`→仅日志、未知→500 通用文案。
- 开发调试：仅开发环境显式装配 `risego.WithErrorHandler(risego.DevErrorHandler{})`：`view.*` 错误输出转义 HTML 错误页（`request_id`、路由模板/方法/路径、状态码、错误码、验证字段、完整 `cause` 链与定位）；非 `view.*` 保持默认包络与状态码并在 JSON 顶层附 `debug`；流式已 commit 后不覆盖响应。生产 MUST 使用默认处理器（不泄漏 SQL/堆栈/内部路径）；TP5.1 Hook 到中间件/`event.Bus`/`orm.Hooks`/`OnShutdown` 的固定映射见 `docs/02-总体架构设计规范.md` §7.1（不新增通用 Hook/Behavior 总线）。

---

## 数据层

### 连接与 QueryBuilder

```text
pool, err := database.Open(ctx, database.Options{DSN: os.Getenv("RISEGO_DATABASE_DSN")})
db := database.New(pool, database.WithMetrics(m), database.WithDebugTxGuard())
defer db.Close()

users, err := db.Table("user").
	Field("id", "username").
	Where("status", 1).
	WhereIn("role", "admin", "staff").
	WhereLike("username", "%tom%").
	OrderBy("id", database.Desc).
	Page(1, 15).
	Get(ctx)                       // []map[string]any（TP select() 心智）
```

- 值全参数化；标识符白名单 + 引号包裹（保留字 `"user"` 可用）。
- 边界：`Where(col, nil)`→`IS NULL`；`WhereIn` 空→恒假 `1=0`；
  `Limit(0)` 报错（无限制用 `NoLimit()`）；写操作空条件 panic（逃生口
  `AllowFullTable()`）；`Limit`/`Page`/`NoLimit` 混用后调用者覆盖（ADR-058）；
  默认严格范围（ADR-086）：未声明范围的读查询构建期返回 `invalid_argument`，显式无限读取用 `NoLimit()`；
  1.x 兼容逃生口 `database.WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 仅恢复 `LIMIT 0` 安全空集（非无限读取）。
- 写：`Insert` / `InsertGetID`（`RETURNING id`）/ `InsertAll`（分块）/
  `Upsert` / `Increment` / `Decrement` / `Update` / `Delete`。
- 聚合：`database.Sum[int64](ctx, b, "amount")` 等（空集返回零值）。

### 事务（D10：显式传参）

```text
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	if _, err := tx.Table("orders").Insert(ctx, order); err != nil {
		return err // 回滚
	}
	return tx.Table("wallet").Where("user_id", uid).Decrement(ctx, "balance", 1)
}, database.Isolation(database.Serializable))
```

- 嵌套事务用 `SAVEPOINT`（`tx.Transaction`）；序列化冲突 `db.WithRetry`。
- Debug 构建 `database.WithDebugTxGuard()`：事务闭包内误用 `db`（含 ORM）
  直接 panic——事务泄漏在开发期拦下。
- 事务后事件：`tx.OnCommit(func(){ … })`；回滚不执行（ADR-003）。

### 泛型 ORM

```text
type User struct {
	orm.Model                     // ID/CreatedAt/UpdatedAt/DeletedAt
	Username string `db:"username"`
	Email    string `db:"email"`
}

func (User) TableName() string { return "user" } // 默认 snake_case 单数，可省略

repo := orm.New[model.User](db)  // 传 tx 即走事务

u, err := repo.Find(ctx, 100)    // 未命中 → errs.ErrNotFound
_ = repo.Create(ctx, &model.User{Username: "tom"}) // 回填 ID + UTC 时间戳
_ = repo.Delete(ctx, 100)        // 软删除（deleted_at），Unscoped() 关闭过滤
page, _ := repo.Query(ctx).Where("status", 1).Paginate(ctx, 1, 15)
```

- **默认路径**（唯一权威表见 `docs/04-数据库与ORM设计规范.md` §0.1）：业务模型查询/列表默认 ORM `Find`/`Query...Get/First/Paginate`；PUT 完整更新用 `UpdateFields`（生成 CRUD 同款），PATCH 部分更新/显式 NULL 用 `orm.Optional[T]` + `orm.PatchOf` + `UpdatePatch`，读改写差异列用 `UpdateChanged`；`Save` 用于整模型全列保存，`UpdateByID` 仅用于白名单过滤后的动态 map，批量/性能路径用 `UpdateByIDs` 或底层 QueryBuilder。
- **增量查询辅助（V2.0/ADR-077）**：`Builder.Value(ctx, col)`/`Column(ctx, col)` 提取单列（`Field` 是选列 SQL，不可混用；`Column` 默认严格下需显式范围）、`Builder.Chunk(ctx, size, fn)` 主键 keyset 分块（不得与 `Limit/Page/NoLimit` 混用，显式排序只允许主键单列）、`OnlyTrashed()` 仅看已软删行（与 `Unscoped` 互斥，受保护不可被 `WhereOr` 绕过）、`Scope(scopes...)` 应用普通 `func(*Builder[T])` 范围、`Repository.ForceDelete(ctx, id)` 物理删除（租户 fail-closed、触发删除 Hooks、0 行 `ErrNotFound`）；普通 `Delete` 对软删除模型仍保持软删。
- **关联关系示例**：HasMany/HasOne/BelongsTo/ManyToMany 的完整最小示例与租户约束见 `docs/04-数据库与ORM设计规范.md` §5.7；默认使用声明式 `With*` + 显式 `Preload`（`WithAutoPreload` 默认关闭），`Load*` 仅作非声明式临时加载，单次批量 `IN` 加载不会产生 N+1。

模型事件：`orm.Hooks[T]` 显式注册 `BeforeCreate/AfterCreate/BeforeUpdate/
AfterUpdate/BeforeDelete/AfterDelete`；Before 钩子错误中止 SQL，After 钩子错误**不会自动回滚**已执行写入（需原子性请在显式事务内调用并透传错误，文档 04 §5.1）；模型任意 `float32/float64` 字段在构造期报错（D18；金额须用 decimal/pgtype.Numeric）。

### Schema 与迁移

```text
func (m createUsers) Up(b *schema.Builder) error {
	b.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}
```

`rise make:migration` 生成骨架；破坏性迁移文件名加 `_destructive` 并需
`AllowDestructive()`；不可逆迁移实现 `Irreversible() bool`。

---

## 认证与会话

```text
store := memory.New()                      // 生产：redis.New(rdb, time.Hour)
app.Use(middleware.Session(store, session.Config{Secure: true}))
app.Use(middleware.CSRF())                 // S03：仅 Cookie 写请求，Bearer 跳过

// 登录（密码 Argon2id，S06/S08）
hash, _ := hasher.Hash(password)
ok := hasher.VerifyOrDummy(hashFromDB, password) // 恒定时间登录路径

// 登录成功必须轮换会话 ID（S05 固定攻击防护）
c.Session().Set("user_id", user.ID)
c.Session().Regenerate()

// 会话便利方法（v2.0，ADR-082）
exists := c.Session().Has("user_id")       // 含 nil 值的键存在性
v, ok := c.Session().Pull("notice")        // 取出并删除
c.Session().Delete("draft")                // 仅存在时标脏
c.Session().Clear()                        // 清空用户/Flash 数据，保留 ID 与 CSRF；销毁用 Destroy

// Cookie 写入/清除（v2.0，ADR-082）：缓冲 Response.Header 写出；
// 默认 HttpOnly=true、SameSite=Lax、Path=/、Secure=true；
// 非法名称/值/属性或 __Host-/SameSite=None 规则违反在写入前 panic，不静默写出危险 Cookie。
c.SetCookie("pref", "dark", risego.WithMaxAge(24*time.Hour), risego.WithPath("/"))
c.ClearCookie("pref")
// 仅本地 HTTP 开发：显式 risego.WithInsecure()（或 WithSecure(false)），禁止生产使用；
// __Host-/__Secure- 前缀与 SameSite=None 规则不降级。流式响应 commit 后不再写 Cookie 头。

// API Token（JWT 仅 HS256/RS256 白名单，S07）
issuer, _ := auth.NewHS256([]byte(secret), "myapi") // 密钥 ≥32 字节
app.Use(middleware.TokenAuth(issuer))
app.Use(middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), "user.update"))
```

---

## 设施组件

### Cache（Memory / Redis）

```text
store := memory.New()                      // 生产：redis.New(rdb)
key := cache.MustKey("user", "100")        // 模块:实体:标识
_ = cache.Set(ctx, store, key, user, time.Minute)  // TTL 必须显式

v, err := cache.Remember[[]model.User](ctx, store, key, time.Minute, func(ctx context.Context) ([]model.User, error) {
	return repo.Query(ctx).NoLimit().Get(ctx) // singleflight 防击穿；显式全量读取
})

release, err := cache.Lock(ctx, store, key, 30*time.Second) // 分布式锁
defer release()
```

Redis 故障**报错不静默**；`cache.Forever` 为显式永久常量。分布式锁使用内部保留键空间 `__risego:lock:<key>`，普通缓存数据方法拒绝以 `__risego:` 开头的 key（ADR-099）。

### Queue（PostgreSQL 驱动，至少一次）

```text
type SendEmail struct{ UserID int64 }

func (j *SendEmail) Name() string { return "send_email" }
func (j *SendEmail) Handle(ctx context.Context) error { /* 幂等业务 */ return nil }

_ = queue.EnsureTables(ctx, db)
_, _ = queue.DispatchDB(ctx, db, &SendEmail{UserID: 100},
	queue.Unique("email:100"), queue.Delay(30*time.Second), queue.MaxAttempts(5))

handlers := queue.HandlerRegistry{
	"send_email": func(payload []byte) (queue.Job, error) {
		var job SendEmail
		if err := json.Unmarshal(payload, &job); err != nil {
			return nil, err
		}
		return &job, nil
	},
}
worker := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithConcurrency(4), queue.WithMetrics(m))
```

`SKIP LOCKED` 多 worker 认领；租约超时重投（**至少一次**，Job 必须幂等）；
失败退避重试后入 `rise_failed_jobs`；Handler `Handle` panic 恢复重试，构造器 panic/nil Job 按还原失败归档（V2.0/ADR-084）；优雅停机（`WithShutdownTimeout` 默认 30s，自停机信号计时，drain 在途任务；未派发任务共享单次 5s 预算重排）。

### Scheduler / Event / Storage / Mail

```text
sched := schedule.New().WithLocker(store)  // 多实例 cache.Lock 互斥
_ = sched.EveryMinute("clean", cleanFn)
_ = sched.DailyAt("reports", "02:00", genFn, schedule.WithTimezone(loc))

bus := event.NewBus()
event.Subscribe[UserRegistered](bus, func(ctx context.Context, e UserRegistered) error { ... })
_ = bus.Dispatch(ctx, UserRegistered{UserID: 1})
_ = event.DispatchAfterCommit(ctx, tx, bus, UserRegistered{UserID: 1}) // ADR-003 显式传 tx

store, _ := local.New("./storage")          // S11：拒绝路径穿越/符号链接逃逸
_ = store.Put(ctx, "uploads/a.png", r)

mailer, _ := smtp.New(mail.SMTPConfig{Host: "smtp.x.com", Port: 465, From: "n@x.com", UseTLS: true})
_ = mailer.Send(ctx, mail.Message{To: []string{"a@x.com"}, Subject: "hi", Text: "hello"})
```

---

## 可观测性

```text
m := metrics.New()                                // §11.2 十项指标，命名冻结
app.Use(middleware.Metrics(m))                    // HTTP 指标（route=模板，防高基数）
db := database.New(pool, database.WithMetrics(m)) // 查询耗时/慢 SQL（>200ms）
worker := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithMetrics(m))
r.Get("/metrics", ...)                            // 挂 metrics.Handler()

app.Use(middleware.Trace())                       // OTel：X-Trace-Id + 日志 trace_id
                                                  // TracerProvider 在 bootstrap 安装

app := risego.New(risego.WithHealthChecks(map[string]risego.HealthCheck{
	"db":    func(ctx context.Context) error { return db.Ping(ctx) },
	"redis": func(ctx context.Context) error { return rdb.Ping(ctx).Err() },
}))
// 自动注册 /healthz（Liveness）与 /readyz（Readiness，单项 500ms 超时）
```

优雅停机（总纲 §11.5 五阶段固定顺序；`App.Shutdown` 只执行已注册 hook，不拥有资源）：

```text
// 可编译参考：examples/snippets/lifecycle；独立进程：queue:work / schedule:run 由 CLI 信号 context 驱动组件自身 Run/WithShutdownTimeout 排空（推荐默认）。
// 进程内同用：组件 WithShutdownTimeout 必须严格小于 App 阶段/Hook/剩余预算（默认 StageScheduler=15s、StageQueue=30s，
// 而组件默认 30s，不能直接组合）；标准组合：Runner 10s、Worker 20s。
runner := schedule.New().WithShutdownTimeout(10 * time.Second)
worker := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithShutdownTimeout(20*time.Second))
app := risego.New(risego.WithDB(db), risego.WithShutdownConfig(risego.ShutdownConfig{
	TotalTimeout: 60 * time.Second,
	StageTimeout: map[risego.ShutdownStage]time.Duration{
		risego.StageScheduler: 15 * time.Second,
		risego.StageQueue:     30 * time.Second,
	},
}))
// 进程内：StageScheduler/StageQueue hook 分别 cancel() 并等待 runner.Run / worker.Run 返回（Worker 无 Stop 方法）。
app.OnShutdown(risego.StageQueue, "queue", func(ctx context.Context) error {
	cancel()
	return <-done
})
// Server → after-requests → scheduler(15s) → queue(30s) → flush → close
// DB/Redis 关闭由 bootstrap 注册的 StageClose hook 完成（Starter 默认已注册）
```

---

## 配置与密钥（S20）

```bash
go run . config:check    # 必需环境变量 + 密钥强度（最小长度）+ .env 提示
```

```text
cli.Execute(cli.Options{
	App:         app,
	DB:          db,
	RequiredEnv: []string{"RISEGO_DATABASE_DSN"},
	SecretEnv:   map[string]int{"JWT_SECRET": 32},
})
```

---

## 测试

README 内代码块为示意片段（`text`）；完整可编译示例见 `examples/blog-api`（HTTP/ORM/Queue/Cache/事务）与 `examples/multi-module`；API 符号与过时表述由 `cmd/rise` 文档一致性测试守卫。

```bash
go test ./... -count=1            # 单元
go test -race ./... -count=1      # 并发
go test -tags integration ./...   # 集成测试（-short 跳过 PG；非 short 需真实 PG/Redis，设置 RISEGO_TEST_PG_DSN / RISEGO_TEST_REDIS_ADDR；CI 由 services 注入）
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills  # 文档示例编译门禁（仅编译含 package 的 go 块）
bash scripts/ai-task-run.sh selfcheck --static  # AI 任务夹具静态自检（不写正式台账）
```

示例矩阵见 [`examples/README.md`](examples/README.md)（blog-api / multi-module / idempotency / template / plugin-hello）；
AI 上下文统一入口见 [`docs/ai-context.md`](docs/ai-context.md)（首次阅读清单、使用/贡献路径、稳定 API/禁止项/验证命令）；AI 开发任务集见 [`docs/ai-tasks.md`](docs/ai-tasks.md)，正式结果台账见 [`docs/ai-task-ledger.md`](docs/ai-task-ledger.md)。

---

## 目录结构

框架仓库（应用仓库由 `rise new` 分离生成）：

```text
risego/
├── cmd/rise/            # 全局脚手架（new/make:*/doctor）
├── 根包                  # App/Context/Router/响应/错误映射
├── errs/                # 第 0 层错误包（所有层共用）
├── database/ schema/ migrate/ orm/ paginate/
├── validate/ cache/ session/ auth/ crypt/ middleware/
├── queue/ schedule/ event/ storage/ mail/ metrics/ cli/ view/
├── internal/{templates,scaffold,doctest,apisurface}/
├── examples/blog-api/   # 可运行示例（完整 MVC 页面 + /api/v1 API + 用户 CRUD/关联列表/缓存/Outbox）
├── examples/multi-module/ # 多模块示例（catalog/orders 显式装配与导入边界测试）
├── examples/README.md   # 示例矩阵与对应 AI 任务（blog-api/multi-module/idempotency/template/plugin-hello）
├── scripts/ai-task-run.sh # AI 开发任务验收脚本（T01–T15，夹具在 scripts/ai-tasks/）
├── docs/                # 01–06 设计文档 + 模板系统 + ADR + en/ + 快照 + ai-tasks/ai-task-ledger
└── .agents/skills/      # AI 代理技能（16 个）
```

---

## 设计原则速览

1. 基于 Go 标准库 `net/http`（Go 1.22+ `ServeMux` 模式路由），不依赖第三方 Web 框架。
2. 无全局容器、无 Facade：依赖在 `bootstrap` 启动期显式装配（D03）。
3. PostgreSQL 首发（pgx/v5）；事务显式传参，不通过 ctx 隐式携带（D10）。
4. 泛型 ORM（自研，基于 pgx），反射仅用于结构体→列映射且结果缓存（D06）。
5. 错误模型：`errs.Error` 业务码与 HTTP 状态码解耦，生产响应永不泄漏内部信息（S17）。
6. 模型禁 `float32/float64`（D18；金额用 `decimal`/`pgtype.Numeric`）；时间统一 UTC + `timestamptz`（D19）。

## 文档与文档站点

文档站随 `v*` tag 自动构建部署（GitHub Pages，`docs.yml`）；本地预览：

```bash
pip install -r requirements-docs.txt && mkdocs serve
```


| 编号 | 文档 | 说明 |
| --- | --- | --- |
| 00 | 《RiseGo Framework 建设方案》（总纲，仓库外工作区） | 决策 D01–D22、路线图 |
| 01 | [产品需求与总体规划](docs/01-产品需求与总体规划.md) | 定位/边界/版本 |
| 02 | [总体架构设计规范](docs/02-总体架构设计规范.md) | 分层/依赖/生命周期 |
| 03 | [API 设计规范](docs/03-API设计规范.md) | 52 个签名/契约项逐条规范 |
| 04 | [数据库与 ORM 设计规范](docs/04-数据库与ORM设计规范.md) | SQL 规则/边界行为 |
| 05 | [实施与质量验收规范](docs/05-实施与质量验收规范.md) | 测试/CI/门禁 |
| 06 | [错误模型与错误码规范](docs/06-错误模型与错误码规范.md) | 业务码登记表 |
| — | [英文核心文档](docs/en/index.md) | quick-start/handler/orm/error-model |
| — | [模板系统](docs/template/README.md) | `view` 语法 / 配置 / 过滤器 / 错误码 / TP5.1 迁移 |
| — | [快速开始（分层入门）](docs/quickstart.md) | 基础 minimal / 进阶 api|web|admin / 专业 opt-in |
| — | [按任务指南](docs/guides/README.md) · [参考手册](docs/reference/README.md) · [迁移与弃用](docs/migration/README.md) | 按任务选入口 / 规范条款索引 / TP5.1→RiseGo 与 v1.x→v2.0 迁移、集中弃用表 |
| — | [架构边界与包层级](docs/architecture-boundaries.md) / [机器清单](docs/package-layers.json) | core/optional/professional 三层、符号例外与新增抽象准入 |
| — | [ADR 索引](docs/adr/README.md) | ADR-001…099 |
| — | [性能基线](docs/performance.md) / [安全清单](docs/security-checklist.md) / [发布清单](docs/release-checklist.md) | 门禁记录与历史版本 |
| — | [队列契约](docs/queue-contract.md)（Outbox 标准） / [幂等处理规范](docs/idempotency.md) | 异步可靠性与幂等示例（`examples/blog-api`、`examples/idempotency`） |
| — | [PostgreSQL 高级能力配方](docs/pg-advanced.md) / [采用与验证台账](docs/adopters.md) | COPY/LISTEN/NOTIFY/全文检索/pgvector 边界；真实采用记录（当前 0 条待验证） |
| — | [AI 开发任务集](docs/ai-tasks.md) / [AI 任务结果台账](docs/ai-task-ledger.md) | T01–T15 任务文档、夹具/验收脚本与正式结果（首轮 T01–T05 5 条开卷并行记录，未形成总体通过率结论；T06–T15 受控盲测首轮 20 条首次通过 15/20=75%，失败澄清后回归 5/5；r3 受控盲测 20 条首次通过 19/20=95% 达 ≥90% 目标（工作区裁剪+提示词级，非强隔离，强隔离完整复跑待执行）；与真实采用台账分开） |
| — | [示例矩阵](examples/README.md) | 官方示例覆盖能力、运行/测试命令与对应 AI 任务 |

## 里程碑

M0 设计冻结 → M1 垂直切片 → M2 HTTP 完备 → M3 数据层 I → M4 泛型 ORM →
M5 认证会话 → M6 设施 → M7 CLI 生成器 → M8 生产化 → M9 质量与文档 →
**M10 v1.0.0** → v1.1–v2.0 已交付（**当前 v2.1.2**；见 ADR-062–099 与 CHANGELOG）。完整路线图见文档 01 §4。

## v1.7.15 增量（历史，ADR-038/ADR-039）

- Starter 日志按 `config/log.yaml` 装配 slog（JSON/Text + 级别，非法值启动失败），OTel 按 `OTEL_EXPORTER_OTLP_ENDPOINT` 可选装配 Provider 并在停机刷新；仅 HTTP span，DB/Queue 以 trace_id 透传。
- 队列终态失败指标由 retry 修正为 failed；新增 `queue:work --once`、`schedule:run --once`、`Worker.RunOnce`、`Runner.RunOnce`；`doctor --config` 严格校验 starter 配置字段/枚举。
- 调度新增 `Runner.Cron`（5 字段）、`WithLastRunStore` 槽位去重、`schedule/pgrecorder`；新增真实 PG/Redis 多实例与队列 soak 集成测试。
- ORM：批量/按 ID/Upsert 触发钩子（行为变更）；`decimal.Decimal` 读取默认兼容；新增 `LoadManyToMany`/`LoadManyToManyStr`、`Preloader`/`WithPreloader`/`Builder.With`。
- Session 新增 `Flash`/`GetFlash`/`Flashes`；memory 驱动过期清扫；Cache 新增 `WithJitter`/`WithObserver`。
- OpenAPI 新增 `Document`（components `$ref`/多状态码/安全方案/路由一致性校验）与 blog-api `/openapi.json` 示例；插件新增 `Dependent` 依赖拓扑排序。
- storage 新增 `WithMaxBytes`，local 文件 0600/子目录 0700，S3 真实端点联调测试（env gated）；mail 新增 `RetryPolicy`/`smtp.NewWithPolicy`。
- AI Skills 扩至 16 个；详见 `docs/audit-2026-12-18.md` 与 `CHANGELOG.md` Unreleased。

## 已知限制（累计至 v2.1.2）

- **PostgreSQL 支持范围（v2.0.1）**：仅支持 PostgreSQL 18；PostgreSQL 16 自 v2.0.1 起不再属于支持矩阵，`rise doctor` 拒绝低于 18 的服务端版本。

- **v1.7.12 嵌套事务边界（ADR-037）**：内层清理失败或返回序列化冲突/死锁（40001/40P01）会使根事务不可提交，外层捕获错误后仍会回滚并返回错误；序列化冲突重试请用 `database.WithRetry` 包裹整个 `DB.Transaction`。
- **v1.7.12 After Hook 语义（ADR-037）**：After 钩子在 SQL 执行后运行并原样返回错误，不自动回滚写入；非事务调用下写入已持久化，需要原子回滚时在显式 `DB.Transaction` 内调用并透传错误（1.x 行为不变，文档 04 §5.1）。
- **v1.7.11（ADR-036）**：v1.7.10 在 1.x 内移除 MySQL/SQLite/Dialect API 记为**历史兼容例外**；自 v1.7.11 起 1.x 严格冻结公开 API，破坏性变更仅允许 `/v2`，CI tag/PR/main 均执行 API 兼容门禁。
- **v1.7.11 队列/审计/OIDC/State 边界**：`queue.Worker` 停机默认等待在途任务最多 30s（`queue.WithShutdownTimeout` 可调），超时取消任务并立即按重试重排；Handler MUST 尊重 ctx。异步 `audit` 在 App Shutdown `StageFlush` 自动排空，observer 可能被并发调用（须并发安全）。`oidc.MemoryStateStore` 仅单实例/测试用（过期清理 + 上限 4096），多实例需共享 `StateStore`。
- **v1.7.11 Starter 默认值**：`/metrics` 仅在配置 `METRICS_TOKEN` 时注册；配置 `RISEGO_AUTH_SECRET`（≥32 字节）才启用 `middleware.TokenAuth`；配置 `REDIS_ADDR` 使用 Redis Session，否则保留内存 Session（仅单实例/开发）并记录警告。
- **v1.7.10（ADR-035，BREAKING）**：框架仅支持 PostgreSQL；MySQL/SQLite 适配器、`Dialect`/`Dialecter` 与非 pgx 后端接口已移除，升级迁移说明见 CHANGELOG v1.7.10。
- **v1.7.9（ADR-034）**：OIDC 默认仅允许 HTTPS 端点（本地 HTTP 开发需显式 `AllowInsecureHTTP: true`），新增 `LoginState`/`StateStore` 辅助与 JWKS `Cache-Control` 边界；`database.Open` 默认连接池为 `MaxConns=20/MinConns=2/ConnMaxLifetime=30m`（显式参数优先）；查询超时与启动重试默认不启用，分别通过 `database.WithQueryTimeout` 与 `Options.ConnectRetries/ConnectRetryBackoff` 显式开启；`OnCommit` 默认有界执行器（2 worker/256 队列，队列满降级执行并记 Warn（不丢弃；V2.0/ADR-083 默认溢出 goroutine 上限 64，n<=0 回退默认，超限内联执行）；可配置同步降级与失败观察器见 ADR-050）；`audit` 支持 `WithAsyncBuffer/WithPath/WithObserver`；迁移预构建全部迁移并支持 `WithLockTimeout`；RBAC `NewStoreWithCache` 仅限单实例且共用同一 Store 实例（多实例必须使用 `NewStore` 实时查库）；ORM `Paginate`/`CursorPaginate` 单页上限 100；脚手架 CRUD 与 `/admin` 默认 `requireAuth` 与分页 1..100；Release 依赖 `verify`+`security` 并执行 `version-check.sh --release`。
- 框架仅支持 PostgreSQL（ADR-035：MySQL/SQLite 适配器与 `Dialect` 抽象已移除）。
  `WhereJSONPath`/`OrJSONPath` 的参数为数值/数字形态字符串时按数值比较 JSON number，bool 按布尔，其他字符串按文本；
  需要始终按文本（字典序）比较时用 `WhereJSONTextPath`/`OrJSONTextPath`（ADR-099）；
  `WhereJSONContains`/`WhereJSONKeyExists` 使用 `@>` / `jsonb_exists`。
- 读查询默认严格范围（ADR-086）：未声明 `Limit`/`Page`/`NoLimit` 在构建期返回 `invalid_argument`
  且不执行 SQL（见文档 04 §4.2 与 ADR-005/058/064）；显式无限读取用 `NoLimit()`；`Limit(0)`/非法分页报错。
  1.x 兼容逃生口 `database.WithoutRequireQueryLimit()`、`(*QueryBuilder).WithoutRequireQueryLimit()` 或
  `orm.WithoutRequireQueryLimit[T]()` 仅恢复旧的 `LIMIT 0` 安全空集（不是无限读取），嵌入子查询/CTE/UNION 分支不放宽；
  `WithRequireQueryLimit()`/`RequireQueryLimit()` 保留为显式要求严格（覆盖逃生口）。
- 本地 HTTP 开发使用 Session 时须显式改用非 `__Host-` Cookie 名、关闭
  `Secure` 并设置 `AllowInsecure: true`（v1.7.3 起未显式声明会在启动配置校验拒绝；
  `__Host-` 前缀强制 Secure/Path=/、无 Domain，非法配置启动即报错）。`session.Config.Validate`
  同时校验 CookieName/Path/Domain 非法字符与 `__Secure-` 前缀；`middleware.Session` 经缓冲
  `Response.Header` 写 `Set-Cookie`（流式 commit 后仅保存数据不写头）。`Context.SetCookie/ClearCookie`
  默认安全属性与上述规则一致，非法 Cookie 输入在写入前 panic；不提供全局 Cookie/Session Facade。
- ORM 模型重复列名/非法表名列名在构造期报错，不再静默覆盖（CORE-007）。
- 限流：`middleware.RateLimit` 为单实例内存实现；多实例部署使用
  `middleware.RedisRateLimit`（Q2b）。
- cache 三驱动 `Incr` 语义统一：保留既有 TTL；键不存在/已过期从 0 起算且
  新键无 TTL；`cache/database` 基于 PostgreSQL。
- `session/database` 过期记录经 `Store.RegisterPurge` 一行挂到
  `schedule.Runner`（每分钟执行，多实例互斥由 Runner 的 LockStore 保证）。
- `queue.DispatchTx` 事务内投递使用 PostgreSQL 事务（Redis 非事务存储按 ADR-008 边界排除）；
  Redis 队列后端携带 trace_id，且失败归档与 `RetryFailed` 重投保留 trace（与 PG 一致，历史数据空串）。
- 队列租约所有权（`Claimed.ClaimToken` + 可选 `queue.FencedBackend`）由内置
  PG/Redis 驱动实现并经 Worker 使用；外部自定义 `Backend` 未实现
  `FencedBackend` 时仍走旧语义、不具备旧 Worker 隔离保护（ADR-024，v2.0 统一）。
  租约过期计一次尝试，达到 `max_attempts` 自动归档；内置驱动实现
  `RenewingBackend`，Worker 默认续期长任务（`WithLeaseRenewal(false)` 可回退旧租约超时语义）。
- Session 的 `VersionedStore` CAS 由内置 memory/redis/database 驱动实现；自定义外部
  Store 未实现该接口时保持整对象覆盖语义（并发写可能丢失更新，ADR-025）。
- `ShutdownConfig` 默认总预算 60s（`WithShutdownConfig` 可覆盖）；超时后忽略 ctx 的
  hook 不再阻塞停机（后台 goroutine 仍可能运行，hook 应尊重 ctx）。`OnCommit` 自
  v1.7.9 起默认启用有界 worker pool（2 worker/256 队列，可用 `database.WithOnCommitConfig`
  调整），队列满时降级执行（不丢弃；`WithOnCommitOverflow(Sync)` 可同步降级，
  `WithOnCommitOverflowLimit` 默认上限 64（V2.0/ADR-083：n>0 显式、n<=0 回退默认；超限内联执行不再新增 goroutine），
  `WithOnCommitFailureHandler`/`OnCommitError` 可观测失败，ADR-050/083）。注入 `WithDB` 时 App 在 StageFlush 前自动等待 `WaitOnCommit`；仅直接持有 DB 且未注入 App 时才需在退出路径自行调用 `DB.WaitOnCommit(ctx)`，`DB.Close` 由 bootstrap 注册的 `StageClose` hook 负责；关键持久事件仍应使用 `DispatchTx`。
- `auth.SetCanFunc`、`auth.Can` 与 `middleware.RequirePermission` 保留兼容但已 Deprecated，新代码
  使用 `middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), action)` / 实例级 `auth.Policy`
  （ADR-025/052）；计划 **v2.0 移除**。插件包级注册表已随 ADR-047 移除，v2 清退矩阵见 ADR-052。
- **v1.7.5（ADR-030）**：`config.Load` 严格拒绝未知 YAML 字段并支持嵌套环境变量（`PREFIX_<NAME>_<OUTER>_<INNER>`）与 `time.Duration`；`bootstrap.New` 返回三值（含 error），脚手架默认接线 BodyLimit/Metrics/Trace/RateLimit/CORS/Session/CSRF 与 `/metrics`。
- **v1.7.4（ADR-029）**：404/405 `RoutePattern()` 固定为 `unmatched`/`method_not_allowed`；`AccessLog/Metrics` 记录映射后最终状态码；`context.Canceled` 返回 499 空响应；Redis 限流改为单 hash 令牌桶；`WhereIn` 上限 5000；慢查询新增 Warn 日志（默认 200ms）；Session 纯读取不再每请求写存储/重发 Cookie；调度同任务执行中跳过后续 tick。
- **v1.7.3（ADR-028）**：CSRF Bearer 仅对 TokenAuth 已验证主体跳过、JSON 仅接受 `X-Csrf-Token` 头；Session 非 `__Host-` 关闭 Secure 需显式 `AllowInsecure`；SMTP 默认强制 STARTTLS（`RequireTLS` 显式 false 可放宽）；上传默认拒绝可渲染/可执行扩展名与嗅探不符并收紧权限 0600/0700；静态资源使用 `os.Root` 并设置 `Cache-Control`；`SecurityHeaders()` 默认下发 CSP/HSTS/Permissions-Policy；`readyz` 并行检查且响应脱敏。
- **v1.7.2（ADR-027）**：默认请求体/上传总大小上限 8MB（含 JSON/表单，超限 413）；`WhereRaw` 校验占位符数量且引号内 `?` 不再改写；`WhereJSONKeyExists` 改为 `jsonb_exists`；`CursorPaginate` 保留 Builder 条件并由自有排序接管；`WithMaxUpload` 语义变为请求体总上限。
- **v1.7.1 BREAKING（ADR-026，后续 ADR-035 进一步移除 `SQLTx`/`QueryExecer`/`CommandTagFromSQL` 等非 pgx 符号）**：`database.Executor`、`DB.Query/Exec`、
  `Tx.Query/Exec` 返回 `database.Rows/Result`（不再暴露 `pgx.Rows`/`pgconn.CommandTag`）；
  `AdaptRows/AdaptResult` 参数为 `any` 并兼容旧调用。PG 连接管理入口（`Open/New/AfterConnect/Pool/Acquire/TxOption`）
  仍为显式 PostgreSQL 驱动 API。自定义实现与类型声明需按 CHANGELOG 迁移。
- `plugin.Deps.DB` 为最小接口 `plugin.Database`；`plugin.Register` 同一 App 只允许调用一次。
- `plugin` 包与插件契约标记**实验性**（v1.5.x 内可能调整）；官方插件
  `storage/s3` 先行验证，契约冻结前不建议第三方大规模接入。v1.7.15 新增可选
  `plugin.Dependent` 依赖拓扑排序（缺失/循环依赖报 invalid_argument），仍无运行期加载与反射发现。
- `storage/s3` 的单测基于 S3 兼容模拟端点；真实 AWS/MinIO 联调经环境变量
  `RISEGO_TEST_S3_ENDPOINT`/`RISEGO_TEST_S3_BUCKET` 显式启用（`-tags integration`，未设置自动跳过）。
- `view` 模板渲染基于 `html/template`，不提供渲染中强制取消/超时；不开放
  `raw`/`SafeHTML` 或通用 `template.HTML` 直通（S02）；唯一受控例外是应用层显式注册的
  受信模板函数（Web/Admin Starter 的 `pagination` 组合 `paginate.Links` 输出受控 `<ul class="pagination">`，
  全部动态值转义并保留非页码查询参数），`view` 不依赖 `paginate`。V2.0/ADR-076 已支持
  L2 标签（`switch/case/default`、`compare`、`range/in/notin/between/notbetween`）、
  `volist` `offset/length/mod/empty` 与 `include var/value`（显式作用域、自动转义保持）；
  编译产物/依赖图持久化不在 v1.6.x，调用方需控制模板复杂度与数据规模。`Globals` 的
  map/slice/array 在 `New` 时递归冻结，其他指针/自定义结构按“启动后只读”契约使用。
- JWT `jti` 吊销仅经 `auth.WithRevocationCheck` 回调判断，不内置共享吊销存储；多实例需业务接入共享吊销源（如 Redis/数据库）。
- MFA 不生成恢复码/备用码；`auth/mfa.MemoryReplayGuard` 仅单实例内存实现，多实例须提供共享 `ReplayGuard`。
- ORM `Paginate` 的 `perPage` 与 `CursorPaginate` 的 `limit` 上限 100（超限返回 `invalid_argument`）；生成 Controller 对 HTTP `per_page` clamp 到 1..100。
- 脚手架生成的 CRUD 与 `/admin` 默认要求已认证并拒绝未认证访问（401）：根 `routes/auth.go` 导出 `RequireAuth`，生成的模块路由位于 `app/<module>/routes/<table>.go` 并通过显式 `auth` 参数注入该认证包装；需自行装配 TokenAuth 或 Session+RBAC；`/admin` 不生成登录页/密钥。阶段一/二 `make:resource`（`make:crud` 为兼容别名）生成包含 PUT 完整更新与 PATCH 三态（`Optional`）的 Controller/Service/Validate/路由链路；`--dir` 仅接受合法模块标识符且单项 `make:*` 与 `make:resource` 一致落到 `app/<module>/...`，冲突/非法参数在写入前拒绝且不遗留半套文件。阶段三新增 `rise make:resource`/`make:command`/`make:middleware`/`rise make:module <module>` 标准模块骨架（拒绝 `common`/非法参数、生成式 `module.go` 与 `bootstrap/modules_gen.go` 自动登记、不修改 `bootstrap/app.go`/根 routes、不覆盖用户文件）；完整多模块示例见 `examples/multi-module`，模块依赖边界见 `docs/02-总体架构设计规范.md` §8。

## 安全与支持

- 安全漏洞报告流程见 [SECURITY.md](SECURITY.md)（90 天协调披露）。
- v1.0.x 提供安全补丁；升级指引见各 minor 的 CHANGELOG `BREAKING` 标注。
