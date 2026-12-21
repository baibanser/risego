# 第 13 章 调试

RiseGo 没有全局 `app_debug` 开关，也没有 Trace 工具栏。调试由几块可单独装配的能力组成：开发期错误页（`DevErrorHandler`）、结构化日志（`slog` + `request_id`/`trace_id`）、可选 OTel Trace、数据库慢查询与 ORM N+1 诊断，以及部署前的 `rise doctor`。本章把这些能力串成一条从"报错"到"定位"的路径，并明确生产环境的安全底线。

## 本章解决什么

- 开发时看到带定位信息的错误页或 JSON 调试字段，而不是只有一句 `internal_error`。
- 让一次请求的错误、日志、Trace、队列任务共享同一个可检索的 `request_id` / `trace_id`。
- 发现慢 SQL、N+1 查询与缓存击穿，而不是等线上超时。
- 上线前用 `doctor` / `healthz` / `readyz` 做环境体检。
- 保证调试信息不泄漏到生产响应（S17 错误泄漏、S18 日志脱敏）。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 调试模式 | `app_debug(true)` 全局开关 | 无全局开关；按 `App` 显式 `WithErrorHandler(DevErrorHandler{})` | 调试能力是装配项，不是配置常量 |
| 错误页 | 框架异常模板展示堆栈与文件行 | `DevErrorHandler` 对 `view.*` 输出转义 HTML 定位页；其他错误在 JSON 顶层加 `debug` | `view.*` 错误含文件/行列/片段/包含链 |
| 日志 | `Log::info()` 文件日志 | `slog` 结构化日志，固定键 `request_id`/`trace_id`/`error_code`/`cause` | 错误日志禁止写请求体（S18） |
| SQL 监听 | `Db::listen(function ($sql, ...) {})` | 慢查询阈值日志 + `risego_db_*` 指标 + OTel `db.query`/`db.exec` span | SQL 仅含占位符，参数值只在 Debug 级且脱敏 |
| Trace | 无内置分布式追踪 | `middleware.Trace()` + 可选 OTel Provider，W3C `traceparent` 传播 | 未装 SDK 时 `trace_id` 为空 |
| N+1 诊断 | 手工看 SQL 日志 | `orm.TrackNPlusOne(ctx, ...)` 按表+SQL 形态聚合报告 | 只报告不阻断，需显式绑定到请求 ctx |
| 健康检查 | 无统一入口 | `/healthz`、`/readyz`、`rise doctor --database/--redis/--config/--security` | `readyz` 逐依赖检查，单项 500ms 超时 |

TP5.1 的调试习惯可以保留思路，但写法要整体替换：

```php
<?php
// TP5.1：全局调试开关 + SQL 监听回调
app_debug(true);
Db::listen(function ($sql, $bindings, $time) {
    Log::debug('sql', ['sql' => $sql, 'time' => $time]);
});
try {
    // 业务代码
} catch (\Throwable $e) {
    Log::error('boom', ['message' => $e->getMessage()]);
}
```

## RiseGo 用法

### 13.1 开发错误页 DevErrorHandler

`DevErrorHandler` 零值可用，只在一个 `App` 上显式装配。它分两条路径工作：`view.*` 错误渲染带定位的 HTML 错误页；非 `view.*` 错误先走 `DefaultErrorHandler` 的生产安全包络，再在 JSON 顶层附加 `debug` 对象（`request_id`、`route`、`method`、`path`、`status`、`code`、`fields`、`cause`）。

```go
package debugdoc

import (
	"errors"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/middleware"
)

// NewDevApp 仅在本地开发装配；生产必须使用默认错误处理器。
func NewDevApp() *risego.App {
	app := risego.New(
		risego.WithAddr(":8080"),
		risego.WithErrorHandler(risego.DevErrorHandler{}),
	)
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/debug/boom", func(c *risego.Context) error {
			return errs.Wrap(errors.New("connection refused: 10.0.0.1:5432"),
				"db.deadlock", "数据库繁忙")
		})
	})
	return app
}
```

要点：

- 响应里的 `cause` 是完整错误链文本（含 `errors.Join`），HTML 页逐项 `html.EscapeString` 转义。
- 校验错误（`$validate.Errors`）会展开为 `fields`，但不会附加 `cause`。
- `context.Canceled`（499）不附加调试 `cause`，保持空响应语义。
- 流式响应已 commit 后 `DevErrorHandler` 直接返回，不覆盖响应。

### 13.2 结构化日志与 request_id

`Context` 每请求新建，logger 基底带 `request_id`（16 字符 crypto/rand hex）。装配 `Trace()` 后，`c.Logger()` 自动带 `trace_id`。业务代码直接用 `c.Logger().Info(...)` 即可贯穿，不要自己拼字符串日志。

```go
package debuglogdoc

import (
	"log/slog"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

// NewObservedApp 装配 RequestID / AccessLog / Trace；未安装 OTel SDK 时 TraceID 为空。
func NewObservedApp(logger *slog.Logger) *risego.App {
	app := risego.New(risego.WithAddr(":8080"), risego.WithLogger(logger))
	app.Use(middleware.RequestID(), middleware.AccessLog(logger), middleware.Trace())
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/ping", func(c *risego.Context) error {
			c.Logger().Info("ping", "request_id", c.RequestID(), "trace_id", c.TraceID())
			return c.JSON(map[string]string{"status": "ok"})
		})
	})
	return app
}
```

日志固定键（摘自 `docs/observability.md` §1）：`request_id`、`trace_id`、`method`/`path`/`status`/`duration_ms`、`error_code`、`user_id`、`message`/`cause`。访问日志一请求一条：≥500 Error、≥400 Warn、其余 Info；校验 422 与其他 4xx 记 Info，`client_closed` 499 记 Info。`password`/`token`/`secret`/`authorization` 值必须替换为 `***`，错误日志禁止记录请求体。

Starter 的 `config/log.yaml` 由 `config.Load[LogConfig]("log")` 读取：

```yaml
format: json        # json|text，生产建议 json
level: info         # debug|info|warn|error
```

`RISEGO_LOG_FORMAT` / `RISEGO_LOG_LEVEL` 覆盖文件值。非法 format/level 在启动期返回 `invalid_argument`，不静默降级。

### 13.3 Trace 与跨服务传播

在 bootstrap 安装 OTel TracerProvider 后挂 `middleware.Trace()`：中间件提取 W3C `traceparent`（缺失或非法则新建根 span），起 server span，写 `X-Trace-Id` 响应头，并把 trace_id 同步进 `c.TraceID()` 与 `c.Logger()`。设置 `OTEL_EXPORTER_OTLP_ENDPOINT` 时 Starter 安装 OTLP/HTTP Provider，并在 `StageFlush` 刷新导出；未设置时不初始化导出器。

```bash
export OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318
export OTEL_TRACES_SAMPLER_ARG=0.25      # 采样率 0..1，默认 1
curl -i -H 'traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01' \
  http://127.0.0.1:8080/api/v1/ping
# 响应头包含 X-Trace-Id；日志中 trace_id 与上游一致
```

当前 span 覆盖 HTTP 入口（`middleware.Trace`）、DB 查询/执行（`db.query`/`db.exec`，ADR-044）、Queue 投递/消费（`queue.publish`/`queue.process`）。跨 HTTP → Queue 仍通过 `rise_jobs.trace_id` 字符串贯穿，不建立远端 span link；不需要在 Job 结构体里带 trace 字段。

### 13.4 SQL 监听：慢查询、指标与 N+1

数据库层提供三种互补的观测手段，均不需要全局监听器：

1. 慢查询日志：`database.WithSlowQueryThreshold(d)`（默认 200ms），超阈值记 Warn，字段含 `table`/`op`/`duration_ms`/`sql`，SQL 仅占位符不含参数值。
2. 指标：`risego_db_query_duration_seconds`（histogram）、`risego_db_slow_queries_total`（counter）、`risego_db_pool_conns`（gauge）。
3. OTel span：`DB`/`Tx` 的 `Query`/`Exec`/`Raw`/`QueryRaw` 与 `QueryBuilder` 执行路径创建 client span，属性 `db.system=postgresql`、`db.operation`、`db.sql.table`、`db.statement`（截断 1024，占位 SQL）。

ORM N+1 追踪需显式把 tracker 绑定到请求 ctx，并把同一个 ctx 传给读路径：

```go
package debugnplusone

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type User struct {
	orm.Model
	Posts []Post `db:"-"`
}

func (User) TableName() string { return "doc_user" }

type Post struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (Post) TableName() string { return "doc_post" }

// CheckBatch 一次父查询 + 一次关系 IN 批量查询，tracker 不应标记 Suspicious。
func CheckBatch(ctx context.Context, db *database.DB) error {
	postRepo := orm.New[Post](db)
	repo := orm.New[User](db,
		orm.WithHasMany[User, Post]("Posts", "ID", "user_id", postRepo),
		orm.WithAutoPreload[User](),
	)
	tracked, tracker := orm.TrackNPlusOne(ctx,
		orm.WithNPlusOneThreshold(5), orm.WithNPlusOneMaxArgs(2))
	users, err := repo.Query(tracked).Preload("Posts").NoLimit().Get(tracked)
	if err != nil {
		return err
	}
	_, _ = users, tracker.Report()
	return nil
}
```

`tracker.Report()` 返回 `QueryCount` 与按表 + 归一化 SQL 形态聚合的 `Groups`（`Fingerprint` 不含参数值，`Executions`、`MaxArgs`、`Suspicious`）。只采集 `orm.Repository` 读路径，写操作、`Count`、原生 `database.DB.Query/Raw` 不纳入；tracker 线程安全、最多 256 组指纹，只报告不阻断。

### 13.5 部署前体检

```bash
rise doctor --database --redis --config --security --migrate
# /healthz：静态 up（仅注册 healthChecks 时存在）
# /readyz：逐依赖检查，单项 500ms 超时，失败聚合 503
```

`doctor` 检查 Go 版本、模板版本、模块注册表一致性、DB/Redis 连通性、配置七件套、密钥长度与 `--auth=none` 路由标记；值不打印。应用侧 `config:check` 校验环境变量与 YAML，自定义类型用 `config:check` + `ConfigSchemas`。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 没有 `app_debug` 全局开关：`DevErrorHandler` 只装配到需要调试的那个 `App`，且生产 MUST NOT 装配。切勿把开发错误页带上线，它会暴露内部路径与 cause 链。
    - 没有 Trace 工具栏、没有通用 Hook/Behavior 总线：TP5.1 的 10 个 Hook 位置在 RiseGo 有固定替代（见 `docs/05` §23 与 `docs/02` §7.1），不提供 `Hook::add/listen` 式全局注册。
    - `Db::listen` 的回调模型不成立：慢查询阈值、指标、OTel span、N+1 tracker 是四个独立且默认关闭/低开销的机制，按需要启用。
    - 业务错误一律 `*errs.Error`，判定用 `errors.Is`；调试字段从 `Meta["fields"]` 或 `*validate.Errors` 提取，不能往 `Meta` 里塞 SQL/堆栈/文件路径——`DefaultEncoder` 会把 `Meta` 序列化进响应 `data`。
    - 生产响应永不出现 SQL、DSN、堆栈、内部路径（S17）；日志脱敏 `password/token/secret/authorization`（S18）。调试诉求通过 `request_id` 关联日志解决，而不是把原文写进响应。

## 常见错误与排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 生产响应出现 `debug` 对象或 HTML 错误页 | 误装配 `DevErrorHandler` | 移除该选项，恢复 `DefaultErrorHandler{}` |
| 日志里没有 `trace_id` | 未挂 `middleware.Trace()` 或未安装 OTel SDK | 先挂中间件；未装 SDK 时该键按约定不出现 |
| 上游 trace 断链 | 请求未带 `traceparent` | 确认上游发送 W3C `traceparent` 头 |
| 慢查询没有日志 | 阈值过高或 logger 未注入 DB | 用 `database.WithSlowQueryThreshold` 调低，确认 `database.WithLogger` |
| N+1 报告为空 | 未把 tracked ctx 传给每次查询 | 使用 `repo.Query(tracked)...Get(tracked)`，自定义 preloader 也要用传入的 ctx |
| 校验错误看不到字段明细 | 错误不是 `*validate.Errors` 且 `Meta["fields"]` 缺失 | 用 `ctx.Bind(&dto)` 让框架自动验证，不要手工返回字符串错误 |
| `doctor` 报模板版本不一致 | 生成项目 `.risego-version` 与 CLI 版本不同 | 用匹配版本的 `rise` 重新生成或升级模板 |

## 相关章节

- [第 12 章 错误与日志](11-errors-logging.md)：错误模型、`*errs.Error` 与默认映射。
- [第 8 章 数据库](07-database.md)：查询边界、慢查询指标与事务约束。
- [第 16 章 命令行](15-cli.md)：`rise doctor` 与应用内置命令。
- [第 18 章 安全与性能](17-security-performance.md)：S17/S18 门禁与性能预算。
- 权威参考：[`docs/observability.md`](../observability.md)、[`docs/06-错误模型与错误码规范.md`](../06-错误模型与错误码规范.md)、`dev_error.go`。
