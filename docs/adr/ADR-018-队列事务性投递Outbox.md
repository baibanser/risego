# ADR-018：队列事务性投递（Transactional Outbox）

- 状态：已采纳
- 日期：2026-12-12（v1.4.0 第二梯队 D「Queue 与异步任务体系」）
- 影响文档：queue、docs/queue-contract.md、docs/04 §7、llms.txt

## 背景

总纲 §9.4 承诺「Outbox 模式 v1.2」未落地。当前「先提交业务、后
DispatchDB 投递」存在经典丢失窗口：业务提交成功但投递失败（进程崩溃/
网络故障）→ 任务永久丢失。event 侧 `DispatchAfterCommit`（ADR-003）的
OnCommit 异步路径同样存在该窗口（提交后回调失败仅记日志）。审计与规划
文档（v1.4.0 D 方向）要求 Transactional Outbox。

## 选项

1. **事务内直插 `rise_jobs`**：`DispatchTx(ctx, tx, job)` 在业务事务内
   执行 INSERT——rise_jobs 本身就是队列存储，worker 的 Claim 天然扫描
   已提交的 pending 行。
2. **独立 outbox 表 + relay goroutine**：业务事务写 outbox，relay 转投
   任意 Backend（支持 Redis）。

## 结论

选 1。裁决理由：

- **rise_jobs 即存储**：PG 后端的任务行就在 `rise_jobs`，业务事务内
  INSERT 它 = 原子 outbox，worker 零改动；方案 2 需要新表、relay 进程、
  outbox 行 → 队列行的二次投递（又引入投递失败窗口）与扫描清理运维，
  违反最小化。
- **无投递丢失窗口**：方案 1 的原子性由数据库事务保证；方案 2 的 relay
  转投失败仍是丢窗口（除非 relay 自己也做事务化，循环复杂）。
- **仅 PostgreSQL**：SQLite 无队列场景（ADR-010）、Redis 非事务存储
  （ADR-008 能力差异表）——运行时方言守卫 + 文档双重声明。
- **显式传 tx**：`DispatchTx(ctx, tx, job, opts...)`——docs/04 §7 第 9 条
  （事务显式传参，不经 ctx 探测）与 ADR-003 先例一致。

### 语义边界

- 幂等消费责任不变（ADR-008）：DispatchTx 解决的是**投递丢失**，
  不是 exactly-once。
- 唯一任务：事务内同 key 二次投递 → ON CONFLICT DO NOTHING 静默
  （与 Enqueue 一致）。
- 指标经 `queue.WithDispatchMetrics(m)` option 注入（D03：metrics 无
  全局单例，metrics.New 会注册全局 Prometheus collector）——成功/
  失败分别计入 `risego_queue_jobs_total{result="enqueued"/"enqueue_failed"}`。

## 影响

- 公开 API 新增：`queue.DispatchTx`、`(*PostgresBackend).EnqueueTx`、
  `queue.WithDispatchMetrics`（api-surface 已登记）。
- Backend 接口九方法冻结不动（ADR-008）——EnqueueTx 为 PostgresBackend
  具体方法（接口抽象与事务能力正交）。
- 消费路径零改动（payload 还原/租约/重试语义不变）。
- 责任边界集中文档：`docs/queue-contract.md`（新增，llms.txt 索引）。
- 总纲 §9.4 Outbox 承诺收口（v1.4.0）。
