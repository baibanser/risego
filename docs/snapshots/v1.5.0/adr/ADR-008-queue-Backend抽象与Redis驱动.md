# ADR-008：queue.Backend 抽象与 Redis 驱动（Worker 签名 BREAKING）

- 状态：已采纳
- 日期：2026-12-12（v1.1.0 采纳；v1.3.4 补写文件并修订 Redis 驱动语义）
- 影响文档：queue、cli

## 背景

v1.0 的 queue 与 PG 强耦合：`queue.NewWorker(db *database.DB, ...)` 直接持有数据库
连接，多实例部署、测试与替代存储均被锁死在 PG 表结构上。同时总纲要求队列支持
至少一次投递、失败归档（rise_failed_jobs）与失败重试管理，这些语义需要一个
可替换的存储边界，而不是散落在 Worker 内的 SQL。

## 选项

1. **Backend 接口抽象**（9 方法：Ensure/Enqueue/Claim/Complete/Fail/
   RequeueExpired/Failed/RetryFailed/Lag），Worker 只依赖接口；PG 为默认驱动
   （D13），Redis 为 v1.1 驱动。
2. 保持 db 直连，Redis 驱动以独立包复制一套 Worker 逻辑。两套实现必然漂移，
   重试/租约语义无法收敛。
3. 仅支持 PG，不提供 Redis。放弃轻量部署与已有 Redis 基础设施的场景。

## 结论

选 1。**Worker 签名 BREAKING（v1.1.0）**：
`queue.NewWorker(db *database.DB, handlers, ...)` → `queue.NewWorker(backend queue.Backend, handlers, ...)`；
`queue.Dispatch` 同理。迁移：`queue.NewWorker(queue.NewPostgresBackend(db), handlers, ...)`。

语义契约（写入 `backend.go` 接口注释，任何驱动必须一致）：

- **至少一次投递**：Claim 后在租约内未 Complete 的任务由 RequeueExpired 重投；
  **幂等消费是 handler 的责任边界**——框架保证 at-least-once，不保证 exactly-once。
- **Fail 按 attempts/max_attempts 决定重排或归档**：attempts 必须持久化
  （v1.3.4 修复 Redis 驱动不回写 attempts 导致失败任务无限重试、永不入档）；
  耗尽后归档 rise_failed_jobs（PG 表 / Redis failed list）；RetryFailed 还原
  attempts=0 并保留原 max_attempts/priority。
- **任务唯一性**：PG 用 partial unique index（`WHERE unique_key IS NOT NULL`）+
  `ON CONFLICT DO NOTHING`；Redis 用 unique set，键在任务 pending/running 期间
  持有，Complete/归档时释放，重排期间保留（v1.3.4 语义；此前实现键入队即删，
  唯一约束形同虚设）。
- **租约机制**：Claim 返回时设置 lease，RequeueExpired 周期性把过期 running
  任务重投并返回真实数量（不接受恒返 0 的实现）。

驱动能力差异（如实记录，不做虚标）：

- PostgreSQL：默认驱动（D13），事务化 claim（FOR UPDATE SKIP LOCKED）、
  Lag = 最早 pending 任务的积压秒数。
- Redis：轻量部署 / 已有 Redis 基础设施场景；Lag 返回 ready 条数（v1.3.4
  契约收口：接口注释已改为「积压指标，按驱动语义」，秒数化需 data hash
  存 enqueued_at + O(n) 扫描，收益不抵复杂度，见接口注释）；不覆盖
  migrate/advisory lock 场景（同 ADR-010 的 PG-only 边界）。v1.3.3 前的
  Redis 驱动存在正确性缺陷（attempts 不持久化、promote 丢优先级、unique
  管道误用），v1.3.4 修复并补 miniredis 本地测试。

## 影响

- `queue.NewWorker` / `queue.Dispatch` 签名 BREAKING（v1.1.0，迁移说明见 CHANGELOG）。
- 新增子包 `queue/driver/redisbackend`（运行依赖 go-redis v9；miniredis 仅测试使用）。
- Worker 不再感知存储：重试退避（5s×2 封顶 10min）、并发、租约轮询周期均为 Worker 职责。
- cli `queue:work` 经 Backend 注入工作，组件未注入显式报错（D03）。
- 本文件为索引回填：CHANGELOG v1.1.0 的 BREAKING 说明此前已引用「详见 ADR-008」，
  但文件缺失（v1.3.4 Q9 补齐，doctest 增加 ADR 索引一致性校验防复发）。
