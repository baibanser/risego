# 队列责任边界契约（Queue Contract）

> 本文是 RiseGo 队列的**集中责任边界契约**：框架保证什么、handler 必须做什么。
> 依据：ADR-008（Backend 抽象与至少一次语义）、ADR-018（事务内投递/Outbox）、
> 总纲 §9.2/§9.4。驱动能力差异（PG/Redis）见 ADR-008 能力差异表。

## 1. 投递语义

- **至少一次（at-least-once）**：Claim 后在租约内未 Complete 的任务由
  `RequeueExpired` 重投——同一任务**可能被执行多次**。
- **幂等消费是 handler 的责任边界**：框架不保证 exactly-once。典型手段：
  业务侧唯一键、状态机条件更新（`UPDATE ... WHERE status='new'`）、
  或按任务 ID 去重表。
- **事务性投递（DispatchTx，v1.4.0，ADR-018）**：`queue.DispatchTx(ctx, tx, job)`
  在业务事务内直插 `rise_jobs`——任务与业务写**同事务原子提交**：
  业务回滚则任务回滚；提交后 worker 必然可见。消除
  「先提交业务、后投递失败」的经典丢失窗口。**仅支持 PostgreSQL 事务**
  （PostgreSQL 单库；Redis 非事务存储 ADR-008；ADR-035 起移除 SQLite/MySQL）。

## 2. 唯一任务

- `queue.Unique(key)`：partial unique index（`WHERE unique_key IS NOT NULL`）
  + `ON CONFLICT DO NOTHING`。
- **冲突静默**：重复投递不报错、不产生新行——调用方如需感知冲突，
  自行组合 Unique + 查询。
- DispatchTx 下同事务内同 key 二次投递同样静默（集成测试覆盖）。

## 3. 超时与重试

| 机制 | 行为 |
| --- | --- |
| 租约（lease） | Claim 时设置 `lease_until` 与 `claim_token`；Worker 默认 5m，`queue.WithLease` 可调 |
| 租约所有权（v1.6.1，ADR-024） | 内置 PG/Redis 驱动实现可选 `queue.FencedBackend`：Complete/Fail 校验 `ClaimToken`，旧 Worker 的迟到操作返回 `conflict` 且不影响新租约任务；Worker 自动启用，外部自定义 Backend 回退旧语义 |
| 租约续期（v1.7.0，ADR-025） | 内置 PG/Redis 实现可选 `queue.RenewingBackend.RenewLease`；Worker 默认按 lease/3 续期（`WithLeaseRenewal(false)` 关闭），续期返回 `conflict` 时取消 Handler ctx 并放弃本次结果 |
| 租约过期 | `RequeueExpired` 周期重投并返回重投数量；**过期视为一次尝试**（`attempts+1`），达到 `max_attempts` 原子移入失败归档；PG/Redis Lua 一致；v1.7.4：PG 单条 CTE 语句、Redis 每批 200 循环清空；Worker 空轮询指数退避（上限 5s） |
| 重试退避 | `Fail` 按 attempts/max_attempts 重排：5s 起步 ×2，封顶 10min |
| 归档 | 达到 MaxAttempts（默认 5）→ `rise_failed_jobs`（PG 单条 CTE 原子归档；Redis Lua）；`RetryFailed` 还原 attempts=0 并保留 max/priority（Redis 单条 Lua 原子重建失败列表）；Redis 失败列表 `LTRIM` 保留最新 10000 条 |
| Handler 超时 | worker 以租约时长派生 ctx——**Handle 应尊重 ctx 取消**（长任务超租约将被重投，需幂等） |
| 优雅停机（v1.7.11；V2.0/ADR-084） | Worker 收到停机信号后停止认领新任务；`WithShutdownTimeout`（默认 30s，`d<=0` 非法）从停机信号开始计时，覆盖清理与在途任务等待。宽限期内等待在途任务完成（任务 ctx 不随停机信号立即取消，续租继续）；已认领未派发任务按原 attempts 立即重排，共享单次 5s 预算（耗尽后剩余任务依赖租约过期重投）。宽限期满取消在途任务 ctx，通过 `FailClaimed`/`Fail` 按 `attempts+1` 立即重排（不再等待租约过期）；续期协程在任务收尾前取消并 join。Handler MUST 尊重 ctx，否则停机将继续等待其返回 |
| Redis 原子性（v1.6.1） | Enqueue（unique + 写入）/Claim（弹出 + 写 token + 登记 running）/Complete/Fail/promote/RetryFailed 均为单条 Lua 脚本，消除崩溃丢任务窗口 |
| 批量认领与收尾（v1.7.19 复核，ADR-054） | 可选 `queue.BatchClaimer.ClaimBatch(ctx, lease, limit)`：PG 单条 `FOR UPDATE SKIP LOCKED LIMIT` 批量认领、Redis 合并 promote+认领为单次 Lua 批量弹出；Worker 按空闲 worker 数调用，未实现后端保持逐条 `Claim` 兼容；PG `RetryFailed` 为单条 CTE（`id = ANY($1)`）原子迁移并保留元数据；Worker `complete`/`fail` 使用 5s 独立超时 |
| Redis 任务 ID（v1.7.2） | 计数器键 `rise:jobs:seq` 由 `enqueueLua` 内 `INCR` 分配（多实例/重启唯一）；unique 冲突不消耗序号；首次使用若 seq 键不存在从旧 data/failed 数字 ID 校准；`RetryFailed` 复用旧 ID 后将 seq 推进到最大重投 ID |

## 4. 失败管理

- `Worker.Failed(ctx, limit)` / `RetryFailed(ctx, ids)`：查询与重放。
- 未注册 handler / payload 还原失败：直接判死入档（不重试）；构造器 panic 或返回 nil Job 同样按还原失败入档并记录 `queue.process` span `risego.queue.result=failed` + Error（V2.0/ADR-084），worker 继续处理后续任务。
- `queue.Dispatch` / `DispatchTx`：`MaxAttempts <= 0` 在投递前返回 `invalid_argument`（默认 5）；`Worker.WithLogger(nil)` 启动校验返回 `invalid_argument`。
- panic：Handler `Handle` panic 由 worker recover → 视为失败走重试（失败矩阵 #8）。

## 5. 可观测性

| 指标/查询 | 说明 |
| --- | --- |
| `risego_queue_jobs_total{queue, result}` | 消费侧 `done/retry/failed`；投递侧 `enqueued/enqueue_failed`（DispatchTx + `queue.WithDispatchMetrics`，v1.4.0） |
| `risego_queue_lag_seconds` | 积压指标（PG=最早 pending 等待秒数；Redis=ready 条数，ADR-008）；指标已注册且 `Backend.Lag`/`Metrics.SetQueueLag` 可用，但 Worker 未内置队列名采集，需应用周期调用 `Backend.Lag(ctx)` + `SetQueueLag` 上报（QUEUE-01 审计记录） |
| `Worker.Failed` / `Backend.Lag` | 失败清单与积压查询 |
| Trace | v1.4.0 E2 内建：`WithTraceID(tid)` 投递（PG 落 rise_jobs.trace_id，Redis 落 data hash `id:trace`，v1.4.1 补齐）→ worker 注入 Handle ctx（`queue.TraceIDFrom(ctx)` 读取）+ 日志带 trace_id；v1.7.9 起失败归档与 `RetryFailed` 重投保留/恢复 trace（PG/Redis 一致；历史数据空串） |

## 6. 关键业务事件（Transactional Outbox）标准

适用范围：状态变更会触发必须送达的后续业务（下单/支付/预约确认/账务流水/关键通知等）。

- **MUST**：在显式事务中写入业务数据并调用 `queue.DispatchTx(ctx, tx, job, opts...)`，任务行与业务写同事务原子提交或回滚；当前仅 PostgreSQL（ADR-018 / ADR-035）。
- **MUST NOT**：使用 `event.Bus`、`tx.OnCommit` 或“先提交业务、后 `DispatchDB`”承载关键业务事件——它们是进程内/提交后尽力语义，进程崩溃或投递失败会丢事件；仅用于非关键通知或可重算副作用。
- **幂等消费 MUST**：至少一次投递意味着任务可能重复执行；handler 必须通过业务唯一键、状态条件更新（CAS）或去重表实现幂等（规范见 [幂等处理规范](idempotency.md)）。
- **任务设计**：payload 只含标识与最小必要字段，不写入密钥/敏感数据；`Unique(key)` 冲突静默（需要感知冲突时自行组合查询）；重试次数经 `queue.MaxAttempts` 按业务容忍度设置；trace 经 `queue.WithTraceID` 或 HTTP trace 贯穿；投递侧指标经 `queue.WithDispatchMetrics` 注入。
- **事务边界**：`DispatchTx` 与业务写必须在同一 `DB.Transaction` 内；嵌套事务/序列化失败按文档 04 §7.5 处理（序列化失败标记根事务不可提交，经 `WithRetry` 重试整个事务）；事务内 MUST NOT 发起外部网络副作用。
- **失败管理**：`Worker.Failed` / `cli queue:failed` 查看失败归档，`queue:retry <id>` 重放；重放仍是至少一次投递，handler 须幂等。
- **参考实现**：`examples/blog-api/app/api/service/post.go`（单事务写 post + `DispatchTx`）与 `examples/idempotency/`。

## 7. 责任边界汇总

| 项 | 框架保证 | handler/调用方责任 |
| --- | --- | --- |
| 投递 | DispatchTx 同事务原子（PG） | 业务写与投递放同一事务 |
| 执行次数 | at-least-once | **幂等消费** |
| 租约所有权 | 内置 PG/Redis 实现 FencedBackend（旧 Worker 不能删除/修改新租约任务） | 外部自定义 Backend 需实现 FencedBackend 才具备该保护（v2.0 强制） |
| payload | JSON 编组校验 | Job 必须可 JSON 序列化还原 |
| 超时 | 租约 ctx 派生 | Handle 遵守 ctx；长任务调大 lease |
| 停机 | 停止认领 + 宽限期内等待在途任务；超时取消并立即重排 | Handle 及时响应 ctx 取消 |
| 重试/归档 | backoff + max_attempts + rise_failed_jobs | MaxAttempts 按业务容忍度设置 |
| 唯一性 | partial unique index | Unique(key) 设计（冲突静默） |
| 顺序 | 不保证（优先级仅影响出队次序） | 有序场景用单 worker + 单队列键 |
| 事务 | DispatchTx 仅 PG | 非 PG 场景自行处理「先提交后投递」窗口 |
