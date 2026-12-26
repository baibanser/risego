# 可观测性指南（Observability）

> RiseGo 的可观测性三支柱：结构化日志（slog）、Prometheus 指标、分布式
> trace（OTel 可选）。依据：总纲 §11、ADR-020。安全红线：S18 日志脱敏
> （password/token/secret/authorization 值替换 `***`；SQL 参数仅 Debug 级
> 且脱敏；错误日志 MUST NOT 记录请求体）。

## 1. 结构化日志（slog）

### 固定键名清单（全仓约定）

| 键 | 来源 | 说明 |
| --- | --- | --- |
| `request_id` | Context.reset（每请求 logger 基底） | 16 字符 crypto/rand hex |
| `trace_id` | Trace 中间件 → SetTraceID（v1.4.0 E1：同步进 c.Logger()） | OTel TraceID；未启用 Trace 时为空 |
| `method` / `path` / `status` / `duration_ms` | AccessLog | 一请求一条 |
| `error_code` | AccessLog（v1.4.0 E4） | next 返回 *errs.Error 时的业务码；非 errs.Error 不加 |
| `user_id` | AccessLog | 认证后（*auth.Principal） |
| `message` / `cause` | DefaultErrorHandler 错误日志（R-03） | `message` 为错误包络消息；`cause` 为完整错误链文本（有 cause 时输出，支持 `errors.Join`） |
| `msg` | 各组件 | 万能文本键 |
| `table` / `op` / `duration_ms` / `sql` | database 慢查询（v1.7.4） | 超过阈值（默认 200ms）Warn 日志；SQL 仅含占位符不含参数值；`op` 解析 `WITH` 主语句与写 CTE（写操作不记为 `select`），queue/cache/session/rbac 经 `QueryObserved/ExecObserved` 传固定表名标签（ADR-100） |
| `name` / `id` / `panic` | queue worker | 任务日志（v1.4.0 E2 起带 trace_id） |
| `task` / `started_at` / `error` | schedule | 调度记录 |
| `stage` / `hook` | app 停机钩子 | 优雅停机日志 |
| `event` / `delivery` | event（v1.7.0） | 事件类型与交付语义（进程内 `in-process`） |

### 异步交付语义与统一观测字段（v1.7.0，ADR-025）

不同异步机制的可靠性边界必须明确区分，**Event Bus / OnCommit 派发成功不等于消息已持久化**：

| 机制 | 可靠性 | 进程退出丢失 | 统一观测字段 |
| --- | --- | --- | --- |
| `tx.OnCommit` | 进程内、提交后尽力执行（有界执行器；队列满降级独立 goroutine，不丢弃） | 是 | delivery=in-process, callback panic |
| `event.Bus` / `DispatchAfterCommit` | 进程内同步/提交后派发 | 是 | event, delivery=in-process, error |
| `queue.Dispatch` | 持久化至少一次（PG/Redis） | 否 | queue, job id, name, trace_id, attempts, duration, result |
| `queue.DispatchTx` | 与业务写同事务原子投递（PG） | 否 | 同上 + 事务提交语义 |

统一字段约定：Event/Job Name、Queue Name、Job ID、Trace ID、Attempt、Execution Duration、Failure Reason、Delivery Status（`in-process` / `persisted` / `enqueued`）。需要持久化保证的业务事件 MUST 使用 `queue.DispatchTx`（PG Outbox 语义），不得依赖 OnCommit/Event Bus；关键业务事件标准与幂等消费规范见 `docs/queue-contract.md` §6 与 `docs/idempotency.md`。

### 级别约定

访问日志一请求一条：≥500 Error、≥400 Warn、其余 Info；错误日志只记
`error_code` / `message` / `cause`（有 cause 时完整展开，含 `errors.Join`）/ `request_id`，MUST NOT 记录请求体（S18）。
`DefaultErrorHandler` 的校验 422 与其他 4xx 记 Info、5xx 记 Error；`client_closed` 499 记 Info。

### c.Logger() 与 trace_id

`middleware.Trace()` 装配后（v1.4.0 E1）：`c.Logger()` 自动携带
`trace_id`——handler 与 service 直接 `c.Logger().Info(...)` 即可贯穿。
未安装 OTel SDK 时 TraceID 为空、键不出现。

## 2. 指标（Prometheus，名称冻结——TestMetricNamesFrozen）

| 指标 | 类型 | 标签 | 说明 |
| --- | --- | --- | --- |
| `risego_http_requests_total` | counter | method, route, status | route 为路由模板；未匹配固定 `unmatched`、方法不允许固定 `method_not_allowed`；status 为错误映射后的最终状态码（含全局中间件提前返回错误，v1.7.7）；method 仅保留 GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS，其余归一为 `OTHER`（v1.7.11 P2-01） |
| `risego_http_request_duration_seconds` | histogram | method, route | RED 时延维度；method 同上归一为 `OTHER` |
| `risego_http_inflight_requests` | gauge | — | 进行中请求 |
| `risego_db_query_duration_seconds` | histogram | table, op | buckets 1ms-5s |
| `risego_db_slow_queries_total` | counter | table | 慢 SQL（>200ms） |
| `risego_db_pool_conns` | gauge | state | 连接池 idle/used/max |
| `risego_cache_ops_total` | counter | driver, op, result | 缓存操作 |
| `risego_queue_jobs_total` | counter | queue, result | done/retry/failed + 投递侧 enqueued/enqueue_failed（DispatchTx+WithDispatchMetrics） |
| `risego_queue_lag_seconds` | gauge | queue | 积压（PG=最早 pending 等待秒数；Redis=ready 条数）；可用 `queue.WithLagMetrics(queueName, interval)` 在 Worker 运行期自动采集，或由调用方周期调用 `Backend.Lag(ctx)` 后经 `Metrics.SetQueueLag(queueName, secs)` 上报 |
| `risego_queue_job_duration_seconds` | histogram | queue, result | 任务执行耗时（v1.4.0 E3 补齐；buckets 10ms-30s） |
| `risego_schedule_runs_total` | counter | task, result | 调度执行 ok/failed/skipped |

### 默认仪表盘建议

- **RED**（HTTP）：requests/duration/errors 按 route 聚合；错误率 = 5xx/total。
- **USE**（资源）：db pool conns、queue inflight（经 jobs_total rate）、cache ops。
- **队列**：lag（SLO 告警阈值建议 lag_p99 > 60s）、job duration p99、
  retry/failed rate、failed_jobs 积压（`Worker.Failed`）。

## 3. 分布式 trace（OTel 可选）

### HTTP

bootstrap 安装 OTel TracerProvider 后挂 `middleware.Trace()`：
- 提取 W3C `traceparent`（缺失/非法时新建根 span），起 server span、写 `X-Trace-Id` 响应头、`SetTraceID` 同步 Context 与 c.Logger()（E1/v1.7.7）。
- 跨服务调用请确保上游发送 `traceparent`；trace_id 经 `ctx.TraceID()` 与日志 `trace_id` 贯穿。

### HTTP → Queue 贯穿（v1.4.0 E2，ADR-020；v1.4.1 覆盖 Redis）

```text
HTTP handler（trace_id = otel TraceID）
  → queue.WithTraceID(c.TraceID()) + DispatchTx/Dispatch
    （PG 落 rise_jobs.trace_id；Redis 落 data hash id:trace）
  → queue:work 认领（PG claimSQL RETURNING / Redis HMGET id:trace）
  → worker：Claimed.TraceID 注入 Handle 的 ctx + 日志
  → Job 内 queue.TraceIDFrom(ctx) 读取（贯穿终点）
```

- PostgreSQL 与 Redis 队列后端均支持（v1.4.1 补齐 Redis 侧；
  DispatchTx 仍仅 PG，ADR-018/020）。
- `RetryFailed` 重投保留 trace（v1.7.9 起 PG/Redis 失败归档均保存 `TraceID` 并在重投恢复；历史无字段数据为空串）。
- **不需要在 job 结构体里携带 trace 字段**——走 rise_jobs.trace_id / data
  hash 通道，HandlerRegistry 还原机制零改动。
- 汇聚点示例：handler 内读 `c.TraceID()` 传给 service → service 调
  `queue.WithTraceID(tid)` 投递。

### DB

DB 查询/执行 span（v1.7.18，ADR-044）：`DB`/`Tx` 的 `Query/Exec/Raw/QueryRaw/Observed` 与 `QueryBuilder` 执行路径创建 `db.query`/`db.exec` client span（全局 `otel.Tracer("risego")`，未安装 SDK 时 noop），属性含 `db.system=postgresql`、`db.operation`、`db.sql.table`（可用时）、`db.statement`（截断 1024，占位 SQL 不含参数值）；失败记录错误并置 Error 状态。连接池/慢 SQL 指标与 `metrics.NewCollector` 周期采集继续可用（`SetDBPoolConns`/`SetQueueLag`）。

### ORM N+1 追踪（ADR-046，可选）

`ctx, tracker := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(5), orm.WithNPlusOneMaxArgs(2))` 将只读 tracker 绑定到请求上下文；`tracker.Report()` 返回 `QueryCount` 与按表+归一化 SQL 形态聚合的 `Groups`（`Fingerprint` 不含参数值；`Executions`、`MaxArgs`、`Suspicious`）。仅采集 `orm.Repository.queryRows` 读路径（Get/First/Paginate/Cursor/Find/Load*/关系与预加载），写操作、`Count`、原生 `database.DB.Query/Raw` 不纳入；tracker 线程安全、最多 256 组指纹，只报告不阻断、不改变查询结果。

```go
package obsdoc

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

// SafeBatch：一次父查询 + 一次关系 IN 批量查询，不应标记 Suspicious。
func SafeBatch(ctx context.Context, db *database.DB) error {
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

// AntiPatternLoop：循环中逐父行 Get + Preload（父/子 SQL 形态重复 N 次，会被标记）。
func AntiPatternLoop(ctx context.Context, repo *orm.Repository[User], ids []int64) error {
	tracked, _ := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(5))
	for _, id := range ids {
		if _, err := repo.Query(tracked).Where("id", id).Preload("Posts").Limit(1).Get(tracked); err != nil {
			return err
		}
	}
	return nil
}

// AntiPatternPreloader：WithPreloader 回调内逐父行查询子表（必须使用传入的 tracked ctx）。
func AntiPatternPreloader(ctx context.Context, db *database.DB) error {
	postRepo := orm.New[Post](db)
	repo := orm.New[User](db,
		orm.WithPreloader[User]("load_posts", func(ctx context.Context, _ *orm.Repository[User], parents []User) error {
			for i := range parents {
				posts, err := postRepo.Query(ctx).Where("user_id", parents[i].ID).NoLimit().Get(ctx)
				if err != nil {
					return err
				}
				parents[i].Posts = posts
			}
			return nil
		}),
	)
	tracked, _ := orm.TrackNPlusOne(ctx, orm.WithNPlusOneThreshold(5))
	_, err := repo.Query(tracked).With("load_posts").NoLimit().Get(tracked)
	return err
}
```

## 4. 健康检查

- `healthz`：静态 up（进程存活）；仅注册了 healthChecks 才存在。
- `readyz`：逐项依赖检查（单项 500ms 超时），失败聚合 503——适合
  K8s readinessProbe。
- `rise doctor --database/--redis/--config/--security/--migrate/--environment`：
  部署前环境体检（v1.4.0 A3/E5）。

## 5. 日志与采集配置清单

- slog Handler：生产 JSON、开发 Text（starter 默认）。
- 采集侧需与 `TestMetricNamesFrozen` 冻结的指标名同步（改名 MUST 评审）。
- 停机顺序（总纲 §11.5）：Server → AfterRequests → Scheduler → Queue →
  Flush（日志/trace exporter）→ Close。


## 6. Trace 上游传播与队列运维（v1.7.7）

- `middleware.Trace` 提取 W3C `traceparent` 并接入 server span；`X-Trace-Id`、`ctx.TraceID()`、
  logger `trace_id` 与队列 `trace_id` 同源贯穿。跨服务调用请确保上游发送 `traceparent`。
- 队列 Lag 采集：`queue.WithLagMetrics("queueName", interval)` 在 `Worker.Run` 期间周期调用
  `Backend.Lag` 并上报 `risego_queue_lag_seconds`，随 Worker ctx 停止且无常驻全局 goroutine。
- 失败任务运维 CLI（`cli.Options.Worker` 注入后可用）：
  `queue:failed --limit N` 列出失败任务（含 max_attempts/priority/trace_id/error），
  `queue:retry <id>...` 原子重投并恢复元数据。
- starter `/metrics`（v1.7.11）：仅配置 `METRICS_TOKEN` 时注册并要求 `Authorization: Bearer <token>`（常量时间校验，失败 401）；
  未配置时不暴露端点（404），生产请同时置于内网/网关鉴权之后。

## 7. 审计日志（audit 包）

`audit.Middleware(sink, opts...)` 在 handler 返回后记录结构化 `audit.Event`（request_id/trace_id/user_id/
action/resource/method/path/route/status/duration_ms/ip/error_code），**不记录请求体**；默认经 `SlogSink`
输出，业务可实现 `audit.Sink` 写入数据库/消息系统。`WithAction/WithResource/WithSkip` 可定制字段与过滤；
sink 写入失败只记录错误日志，不覆盖业务响应。

- v1.7.9：`WithPath(fn)` 可覆盖路径字段（剥离路径参数/敏感段）；`WithAsyncBuffer(n)` 启用有界异步队列
  （worker 串行写 sink，队列满丢弃并记日志，不阻塞业务；默认同步）；`WithObserver(func(result string))`
  回调 `ok`/`error`/`dropped` 供业务接指标。进程内队列不保证跨实例/重启不丢。
- v1.7.11：异步队列在首次非跳过请求时绑定当前 `App` 的 `Shutdown` `StageFlush` 自动排空；sink 与 observer 的 panic 被隔离为 `error`（worker 继续处理后续事件），关闭后事件安全丢弃并记日志；observer 可能被请求 goroutine 与 worker 并发调用，须并发安全。
- v1.7.19 复核整改（ADR-054）：`audit.WithApp(app)` 在构造期显式绑定该 `App` 的 Shutdown 排空（推荐；未指定时保留首请求惰性绑定单 App 兼容，多 App 请各用独立 middleware）。
- `Tx.OnCommit` v1.7.9 起默认有界执行器（2 worker/256 队列），R-07/ADR-042 起队列满降级为独立 goroutine 执行并记 Warn（不丢弃、不阻塞提交路径，`WaitOnCommit`/`Close` 仍等待）；ADR-050 新增 `WithOnCommitOverflow(OnCommitOverflowSync)` 显式同步降级、`WithOnCommitFailureHandler` + `Tx.OnCommitError` 记录 `OnCommit 回调失败/panic` 与 `Overflow` 摘要（handler 可能并发调用，须并发安全）；`event.WithErrorHandler` 观测事务后事件异步监听失败/panic（同步 `Dispatch` 不变）。进程崩溃仍可能丢失未执行回调，关键事件用 `queue.DispatchTx`。
- v1.7.19 复核整改（ADR-054）；V2.0 加固（ADR-083）：`database.WithOnCommitOverflowLimit(n)` 限制队列满降级 goroutine 并发上限；V2.0 默认上限 64（n>0 显式，n<=0 回退默认 64），达到上限时溢出回调在当前提交路径内联执行（不丢弃、不新增 goroutine、可能短暂阻塞该提交）；Worker `complete`/`fail` 收尾 DB 写使用 `WithoutCancel` + 5s 独立超时；`queue.BatchClaimer` 让 Worker 按空闲数批量认领（PG/Redis 内置实现），`RetryFailed` PG 单 CTE 批量重投、Redis Claim 单次 Lua 合并 promote；`schedule:run` 停机排空与 cron 槽位缓存见 ADR-053/054。

## 8. v1.7.15 增补（ADR-038/ADR-039）

### 日志接线（Starter）
- 新生成项目在 `bootstrap.New` 经 `config.Load[LogConfig]("log")` 读取 `config/log.yaml`：
  `format: json|text`（默认 text）、`level: debug|info|warn|error`（默认 info）；env `RISEGO_LOG_FORMAT` / `RISEGO_LOG_LEVEL` 覆盖。
- 非法 format/level 在启动期返回 `invalid_argument`，不静默降级；logger 经 `risego.WithLogger` 注入并用于 `middleware.AccessLog`（同时 `slog.SetDefault`）。生产建议 `format: json`。

### OTel Provider 与 span 边界
- 设置 `OTEL_EXPORTER_OTLP_ENDPOINT` 时，Starter 安装 OTLP/HTTP TracerProvider（`OTEL_TRACES_SAMPLER_ARG` 0..1 采样，默认 1），并在 `app.OnShutdown(risego.StageFlush, "otel", ...)` 刷新导出；未设置时不初始化导出器。
- 当前 span 覆盖：HTTP 入口（`middleware.Trace`，含 W3C `traceparent` 提取）、DB 查询/执行（`db.query`/`db.exec`，ADR-044）、Queue 投递/消费（`queue.publish`/`queue.process`，ADR-044）。`queue.Dispatch/DispatchTx` 未显式 `WithTraceID` 时自动继承当前 span TraceID；worker `queue.process` 属性携带 `risego.queue.trace_id` 与 `risego.queue.result`，Job `Handle` 的 ctx 携带 span 上下文。跨 HTTP→Queue 仍通过 `rise_jobs.trace_id` 字符串贯穿，不建立远端 span link。

### 队列指标 result 语义（测试锁定）
- `risego_queue_jobs_total` 与 `risego_queue_job_duration_seconds`：`done`（成功）、`retry`（未达上限失败并重排）、`failed`（达到 `MaxAttempts` 归档或未知处理器/payload 还原失败等不可重试终态错误，两条分支均记录 duration）；投递侧 `enqueued`/`enqueue_failed`。
- V2.0/ADR-084：未知处理器、payload 还原失败、构造器 panic/nil Job 的 `queue.process` span 同样标记 `risego.queue.result=failed` 与 Error 状态（旧实现仅写指标）；续期协程在任务收尾前取消并 join；停机宽限期从停机信号开始计时，未派发任务批量重排共享单次 5s 预算（预算耗尽后依赖租约过期重投）。
- 终态失败不再记 `retry`；监控面板/告警请按该语义聚合。

### 运维 CLI 与快照
- `queue:work --once` / `schedule:run --once` 执行一轮后退出（供脚本/巡检）；常驻模式仍响应 SIGINT/SIGTERM 优雅停机。
- `schedule:run` 停机时停止新调度，在 `Runner.WithShutdownTimeout`（默认 30s，ADR-053）宽限期内等待在跑任务完成，超时才取消任务 ctx 并等待退出；锁续期使用与停机信号解耦的短超时 ctx。
- `doctor --config` 按 Starter 七件套内置结构拒绝未知字段与非法枚举/数值，并提示应用自定义类型校验使用 `config:check` + `ConfigSchemas`。

### Cache 操作观测示例（WithObserver）
- 包内提供 `cache.WithObserver(store, cache.ObserverFunc(func(op, key string, hit bool, err error) { ... }))`，op 为 get/set/delete/exists/incr/expire；需要接入 `risego_cache_ops_total` 时在回调中调用 `metrics.Metrics.IncCacheOp(driver, op, result)`（result 取 hit/miss/error）。
- `WithJitter` 与 `WithObserver` 仅包装 Store 数据操作，不实现 LockStore；分布式锁请使用原始 Store。

