# examples/idempotency

幂等处理规范的可运行示例（文档 [幂等处理规范](../../docs/idempotency.md)）：
基于 PostgreSQL 唯一键 + 显式事务实现 HTTP/业务请求的幂等键状态机。

## 演示的行为

- 事务内 `INSERT ... ON CONFLICT (key) DO NOTHING` 抢占幂等键；
- 首次请求执行回调并保存响应，后续同 key 同载荷请求重放同一响应；
- 同 key 不同载荷返回冲突（`ErrPayloadMismatch`）；
- 回调失败时整个事务回滚（不残留 processing 记录），允许安全重试；
- 并发同 key 请求只有一个执行回调，其余等待后重放。

## 说明

- 这是**业务层模式示例**，不是框架公共 API；1.x API 冻结下框架不内置幂等中间件。
- 生产落地应补充：幂等键 TTL/归档清理、鉴权与租户维度纳入 key、敏感响应脱敏、
  处理超时/崩溃后游离 `processing` 记录的清理策略、与 `queue.DispatchTx`
  （Transactional Outbox）在同一事务内组合。

## 运行测试

```bash
# 本地 PostgreSQL（默认 root/root@localhost:5432/postgres，可用 RISEGO_TEST_PG_DSN 覆盖）
cd examples/idempotency && go test ./... -count=1
```

## 对应 AI 任务

- 幂等消费/重复执行：[T02-order-outbox](../../docs/ai-tasks/T02-order-outbox.md)
- 任务集总入口：[docs/ai-tasks.md](../../docs/ai-tasks.md)；示例矩阵见 [examples/README.md](../README.md)
