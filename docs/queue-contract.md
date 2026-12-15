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
  （运行时守卫；SQLite 无队列场景 ADR-010、Redis 非事务存储 ADR-008）。

## 2. 唯一任务

- `queue.Unique(key)`：partial unique index（`WHERE unique_key IS NOT NULL`）
  + `ON CONFLICT DO NOTHING`。
- **冲突静默**：重复投递不报错、不产生新行——调用方如需感知冲突，
  自行组合 Unique + 查询。
- DispatchTx 下同事务内同 key 二次投递同样静默（集成测试覆盖）。

## 3. 超时与重试

| 机制 | 行为 |
| --- | --- |
| 租约（lease） | Claim 时设置 `lease_until`；Worker 默认 5m，`queue.WithLease` 可调 |
| 租约过期 | `RequeueExpired` 周期重投并返回真实数量；进程崩溃/kill -9 后任务重投（失败矩阵 #3） |
| 重试退避 | `Fail` 按 attempts/max_attempts 重排：5s 起步 ×2，封顶 10min |
| 归档 | 达到 MaxAttempts（默认 5）→ `rise_failed_jobs`；`RetryFailed` 还原 attempts=0 并保留 max/priority |
| Handler 超时 | worker 以租约时长派生 ctx——**Handle 应尊重 ctx 取消**（长任务超租约将被重投，需幂等） |

## 4. 失败管理

- `Worker.Failed(ctx, limit)` / `RetryFailed(ctx, ids)`：查询与重放。
- 未注册 handler / payload 还原失败：直接判死入档（不重试）。
- panic：worker recover → 视为失败走重试（失败矩阵 #8）。

## 5. 可观测性

| 指标/查询 | 说明 |
| --- | --- |
| `risego_queue_jobs_total{queue, result}` | 消费侧 `done/retry/failed`；投递侧 `enqueued/enqueue_failed`（DispatchTx + `queue.WithDispatchMetrics`，v1.4.0） |
| `risego_queue_lag_seconds` | 积压指标（PG=最早 pending 等待秒数；Redis=ready 条数，ADR-008）；指标已注册且 `Backend.Lag`/`Metrics.SetQueueLag` 可用，但 Worker 未内置队列名采集，需应用周期调用 `Backend.Lag(ctx)` + `SetQueueLag` 上报（QUEUE-01 审计记录） |
| `Worker.Failed` / `Backend.Lag` | 失败清单与积压查询 |
| Trace | v1.4.0 E2 内建：`WithTraceID(tid)` 投递（PG 落 rise_jobs.trace_id，Redis 落 data hash `id:trace`，v1.4.1 补齐）→ worker 注入 Handle ctx（`queue.TraceIDFrom(ctx)` 读取）+ 日志带 trace_id；`RetryFailed` 重投不保留 trace |

## 6. 责任边界汇总

| 项 | 框架保证 | handler/调用方责任 |
| --- | --- | --- |
| 投递 | DispatchTx 同事务原子（PG） | 业务写与投递放同一事务 |
| 执行次数 | at-least-once | **幂等消费** |
| payload | JSON 编组校验 | Job 必须可 JSON 序列化还原 |
| 超时 | 租约 ctx 派生 | Handle 遵守 ctx；长任务调大 lease |
| 重试/归档 | backoff + max_attempts + rise_failed_jobs | MaxAttempts 按业务容忍度设置 |
| 唯一性 | partial unique index | Unique(key) 设计（冲突静默） |
| 顺序 | 不保证（优先级仅影响出队次序） | 有序场景用单 worker + 单队列键 |
| 事务 | DispatchTx 仅 PG | 非 PG 场景自行处理「先提交后投递」窗口 |
