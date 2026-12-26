# examples/idempotency

幂等处理规范的可运行示例（文档 [幂等处理规范](../../docs/idempotency.md)）：
使用框架可选 `idempotency` 包（ADR-047）演示 HTTP 幂等键状态机，
幂等记录与业务写入在同一 PostgreSQL 事务内原子提交。

## 演示的行为

- `idempotency.EnsureTable` 建幂等表（`(scope, key)` 主键、`updated_at` 索引），`HashRequest` 对方法/路径/载荷做长度前缀 SHA-256；
- `idempotency.Run` 在事务内抢占 `(scope, key)`：首次请求执行业务回调并保存响应快照，后续同 key 同载荷重放同一状态码与响应体（`Result.Replayed`）；
- 同 key 不同载荷返回 `idempotency.ErrPayloadMismatch`（`conflict`/409），不执行回调；
- 回调失败/事务回滚（如业务校验失败）不残留 `processing` 记录，允许同 key 安全重试；
- 并发同 key 请求只有一个执行回调写业务行，其余等待后重放；
- `idempotency.WithScope` 隔离租户/用户/业务域维度（同 key 不同 scope 互不干扰）；
- `idempotency.RunTx` 与调用方已有 `database.Transaction`/业务写/Outbox 同事务组合；
- `idempotency.Cleanup` 按 `updated_at` 分批清理过期幂等记录。

## 示例封装

- `EnsureSchema(ctx, db)`：调用 `idempotency.EnsureTable` 并创建示例业务表 `example_orders`。
- `CreateOrder(ctx, db, key, req, opts...)`：校验请求 → `idempotency.Run` 写订单并保存 `{"id","sku","quantity"}` 响应（201）。
- `CreateOrderTx(ctx, tx, key, req, opts...)`：在调用方事务内用 `idempotency.RunTx` 组合幂等与业务写。
- `CleanupExpired(ctx, db, olderThan, opts...)`：包装 `idempotency.Cleanup`。

> 这是业务封装示例，不是框架公共 API；生产落地应补充：幂等键 TTL/归档清理计划、
> 鉴权与租户维度纳入 scope、敏感响应脱敏、遗留 `processing` 记录的清理策略，
> 以及与 `queue.DispatchTx`（Transactional Outbox）在同一事务内组合。

## 运行测试

```bash
# 本机 PostgreSQL（默认 root/root@localhost:5432/postgres，可用 RISEGO_TEST_PG_DSN 覆盖）
cd examples/idempotency && go test ./... -count=1
```

## 对应 AI 任务

- 幂等消费/重复执行：[T02-order-outbox](../../docs/ai-tasks/T02-order-outbox.md)
- 任务集总入口：[docs/ai-tasks.md](../../docs/ai-tasks.md)；示例矩阵见 [examples/README.md](../README.md)
