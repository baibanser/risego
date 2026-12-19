# 幂等处理规范（Idempotency）

> 适用范围：HTTP 写接口重试/超时重放、支付回调与退款、预约/下单去重、
> 队列至少一次消费（`queue.DispatchTx` / `queue.Dispatch`）。
> 依据：`docs/queue-contract.md`（至少一次投递与责任边界）、ADR-008、ADR-018。

## 1. 框架边界

- 框架**不保证 exactly-once**：队列为 at-least-once，租约过期、重试、人工重放都会导致同一任务多次执行；分布式事务/外部回调天然可能重复。
- 框架**不默认启用幂等中间件/表**；提供可选顶层包 `idempotency`（ADR-047，仅依赖 `database`/`errs`），由业务显式调用并放在同一事务中。旧 1.x 责任边界不变：默认不使用不会产生任何表或中间件副作用。
- 幂等处理必须与**业务写在同一事务**：幂等记录、业务状态、Outbox 任务三者要么一起提交，要么一起回滚。`idempotency` 包不提供隐式包裹 HTTP 的中间件（无法劫持业务服务内部事务）；控制器读取 `Idempotency-Key` 后使用 `HashRequest` + `Run/RunTx`。
- 可选包表结构（`EnsureTable` 或迁移）：`(scope TEXT NOT NULL, key TEXT NOT NULL, request_hash TEXT NOT NULL, state VARCHAR(16) NOT NULL, response_status INTEGER NOT NULL DEFAULT 0, response_body BYTEA NOT NULL DEFAULT ''::bytea, created_at/updated_at TIMESTAMPTZ, PRIMARY KEY (scope, key))`；`WithScope(scope)` 实现租户/用户/业务域隔离（默认 `""`），避免同 key 跨租户重放。

## 2. 模式一：HTTP 幂等键（`Idempotency-Key`）

适用：创建订单/预约、发起支付、退款等非天然幂等的写接口。

```text
POST /api/v1/payments
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000

表 idempotency_keys(
  scope TEXT NOT NULL,               -- 租户/用户/业务域（默认 ""），复合唯一键第一段
  key TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  state VARCHAR(16) NOT NULL,        -- processing / completed
  response_status INTEGER NOT NULL DEFAULT 0,
  response_body BYTEA NOT NULL DEFAULT ''::bytea,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (scope, key)
)
```

事务内流程：

1. 计算请求载荷哈希 `request_hash`（key 建议拼接租户/用户维度或使用 `WithScope`，防跨用户撞键）。
2. 在 `DB.Transaction` 内执行 `INSERT ... ON CONFLICT (scope, key) DO NOTHING`，状态 `processing`。
3. `RowsAffected() == 1`：执行业务写（同一 tx），保存响应快照并置 `completed`，提交事务后返回响应。
4. 冲突：读取已有记录——
   - `request_hash` 不同 → 返回冲突（`ErrPayloadMismatch`/`conflict` 409），**不得执行**；
   - `state == completed` → 重放已保存的状态码与响应体；
   - `state == processing` 且记录已提交（异常残留/并发的两阶段实现）→ 返回 `ErrProcessing`/`conflict` 409 请稍后重试，并配置过期清理策略。
5. 处理中失败：业务错误/panic 使事务回滚，幂等记录与业务写一并撤销，客户端可安全重试。
6. 清理：按业务窗口归档/删除过期幂等记录（例如 24h–7d），避免表无限增长。

可直接参考的完整可运行示例：`examples/idempotency/`（含重放、冲突、回滚重试、并发同 key 测试）。

### 2.1 可选 `idempotency` 包（ADR-047，推荐用于新代码）

- `EnsureTable(ctx, db, opts...)`：创建默认表 `rise_idempotency_keys` 并幂等创建 `idx_<table>_updated_at` 索引（P-12，加速 `Cleanup`；生产建议放入迁移并由迁移管理同步该索引；`WithTable(name)` 可覆盖表名）。
- `HashRequest(parts ...[]byte) string`：长度前缀 SHA-256 hex，避免参数拼接歧义。
- `Run(ctx, db, key, requestHash, fn, opts...) (Result, error)`：打开 `db.Transaction`，在事务内执行幂等状态机与 `fn(ctx, tx)`；`Result{Status, Body, Replayed}`，回调失败/panic 自动回滚，允许重试。
- `RunTx(ctx, tx, key, requestHash, fn, opts...)`：在调用方已有事务内使用（与业务写、`queue.DispatchTx` 同事务）；调用方 MUST 将返回错误返回给 `database.Transaction`，否则可能留下 `processing` 记录。
- `WithScope(scope)`：以 `(scope, key)` 作为幂等键，实现租户/用户/业务域隔离；`WithTable` 覆盖表名；多租户场景用 `tenant.Scope(tid, "order")`（`tenant.ID` 来自 `tenant.Require(ctx)`）生成 scope，`tenant.UniqueKey(tid, key)` 可用于缓存/队列键命名空间。
- `Cleanup(ctx, db, olderThan, opts...)`：按 `updated_at` 清理过期记录（默认所有 scope，`WithScope` 限定单 scope，单次最多 1000 行，调用方可循环；依赖 `EnsureTable` 创建的 `updated_at` 索引避免全表扫描）。
- 错误哨兵：`ErrPayloadMismatch`（同 key 不同载荷）与 `ErrProcessing`（未完成记录），错误码均为 `conflict`/HTTP 409。
- 控制器用法（`text` 示意）：校验 `Idempotency-Key` → `hash := idempotency.HashRequest(method, path, body)` → `res, err := idempotency.Run(ctx, db, key, hash, func(ctx, tx) (Result, error) { ... 业务写 + queue.DispatchTx ... }, idempotency.WithScope(userScope))` → 若 `res.Replayed` 直接写回保存的 `res.Status`/`res.Body`，否则按业务响应写回。
- 限制：包不 import 根包 `risego`，不提供全局 HTTP 中间件；`Cleanup` 仅按单次最多 1000 行删除；`processing` 仅应来自异常残留（正常失败随事务回滚）。

## 3. 模式二：消费端幂等（队列 Handler / 事件消费者）

队列至少一次消费，Handler MUST 幂等（`docs/queue-contract.md` §1、§6）：

- **业务唯一键**：如预约 `(movie_id, schedule_id, seat_id)`、支付 `provider_trade_no`、退款 `refund_no` 唯一约束；重复写入命中唯一冲突时按“已处理”处理，而不是报错重试。
- **状态条件更新（CAS）**：
  ```text
  UPDATE "order" SET status = 'paid'
  WHERE id = $1 AND status = 'pending'
  ```
  影响 0 行表示已被处理或状态不合法，按业务幂等返回。
- **去重表（inbox）**：消息/任务 ID 唯一键 + 与业务写同事务插入；重复投递插入冲突即跳过。
- **结果确定性**：Handler 内不依赖时间/随机数生成不可复现结果；或先查已有结果再决定是否重算。
- **Redis SETNX**：仅适合可接受 TTL/单点语义的场景；进程崩溃、TTL 过期后仍会重复，不能替代数据库唯一约束。

## 4. 模式三：支付回调与退款

- 回调验签后，以渠道 `trade_no`/事件 ID 做幂等键，同事务记录回调事件与更新支付状态。
- 不同回调状态的乱序到达：按状态机只允许合法迁移（如 `pending → paid`），重复/过期回调按幂等忽略。
- 退款以业务 `refund_no` 唯一；重试退款前先查既有退款单状态，避免重复退款。
- 回调处理内需要发出后续任务时，使用 `queue.DispatchTx`（Transactional Outbox，`docs/queue-contract.md` §6）与状态更新同事务，consumer 仍须幂等。
- 必须有对账/补偿任务：处理“渠道已成功但本地未收到/未处理成功”的最终一致场景。

## 5. 与 `WithRetry` / 事务组合

- `database.WithRetry` 只重试序列化冲突/死锁（40001/40P01），**仅用于幂等操作**；被包裹的整个事务闭包必须可重复执行。
- 嵌套事务中序列化失败会把根事务标记为不可提交（`docs/04-数据库与ORM设计规范.md` §7.5），应在外层用 `WithRetry` 包裹整个 `DB.Transaction` 重试。
- 幂等记录、业务状态与 Outbox 任务 MUST 同事务；不要在事务提交前向客户端/渠道返回成功。
- 非幂等操作（扣款、发券、外部调用）不要直接包裹 `WithRetry` 或无条件重试。

## 6. 反模式清单

| 反模式 | 后果 | 正确做法 |
| --- | --- | --- |
| 只靠客户端不重试 | 超时/网络抖动仍会重复请求 | 服务端幂等键 |
| 先查后插（无唯一约束） | 并发下竞态双写 | 数据库唯一键/条件更新 |
| 幂等记录在事务外写入 | 业务回滚但幂等键已占用，重试被吞 | 幂等记录与业务写同事务 |
| 同 key 不校验载荷哈希 | 客户端误用 key 覆盖不同业务请求 | 校验 `request_hash` |
| 失败后直接盲目重试 | 重复扣款/重复预约 | 幂等键 + 错误后先查询/对账 |
| 依赖 Redis 锁做最终幂等 | TTL 过期/重启后失效 | 数据库唯一约束兜底 |

## 7. 相关文档

- 队列责任契约与 Transactional Outbox 标准：`docs/queue-contract.md`
- 嵌套事务/序列化失败语义：`docs/04-数据库与ORM设计规范.md` §7.5
- 可观测性（trace 贯穿、失败指标）：`docs/observability.md`
- 示例：`examples/idempotency/`、`examples/blog-api/`（`PostService.Create` 事务内 `DispatchTx`）
