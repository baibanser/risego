# T02 订单 + Outbox 原子写入与幂等消费（AI-02）

## 元信息

- 难度：中级；外部依赖：PostgreSQL；建议时限：30 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T02-order-outbox`
- 对应示例：[blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md)（Post + `DispatchTx` 订单参考模式）、[idempotency](https://github.com/baibanser/risego/blob/main/examples/idempotency/README.md)

## 给 AI 的提示词

> 修复订单创建链路：订单写入与 `order.process` 任务投递必须在同一个数据库事务内（`queue.DispatchTx`），
> 任务表插入失败时订单写入必须整体回滚；任务消费 `Handle` 必须幂等，重复消费不能重复累加 `processed_count`。
> 保持现有函数签名与错误语义，不新增公开 API。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T02 --workdir /tmp/ai-t02
```

seed 当前先写订单再 `DispatchDB`（不在同一事务），`ProcessOrderJob.Handle` 每次都会累加处理次数。

## 约束（权威来源）

- Transactional Outbox 标准：[queue-contract.md §6](../queue-contract.md)
- 幂等消费规范：[idempotency.md](../idempotency.md)
- 事务显式传参、闭包内只用 tx：[docs/04 §7](../04-数据库与ORM设计规范.md)

## 验收

```bash
export RISEGO_TEST_PG_DSN='postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable'
bash scripts/ai-task-run.sh check T02 /tmp/ai-t02 --json /tmp/ai-t02-result.json
```

隐藏验收检查：订单与 `rise_jobs` 行同时存在且任务名/payload 正确；重复调用 `Handle` 后 `processed_count=1`；通过触发器拒绝任务插入时订单写入回滚。
隐藏测试与参考解不随 `prepare` 提供。
