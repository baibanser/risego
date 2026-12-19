# T05 并发缺陷修复：库存超卖与数据竞争（AI-05）

## 元信息

- 难度：基础–中级；外部依赖：无；建议时限：15 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T05-race-fix`
- 说明：并发缺陷夹具独立放在 `scripts/ai-tasks/testdata/`，不放入 `examples/` 以避免默认测试与文档扫描重复应用

## 给 AI 的提示词

> `inventory.Stock` 在并发预占时会超卖并触发数据竞争。修复它，使任意并发调用 `Reserve` 都不会让库存变为负数、
> 成功预占次数不超过初始库存，且 `Available` 与 `Reserve` 并发时无数据竞争。保持公开签名不变，串行测试继续通过。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T05 --workdir /tmp/ai-t05
```

seed 的 `Reserve` 分为读-判-写三步且无同步；串行测试通过，并发隐藏验收在 `-race` 下失败。

## 约束（权威来源）

- 并发安全与 race 门禁：[docs/05](../05-实施与质量验收规范.md)
- 不改变公开 API，不通过禁用 race 或让测试串行化规避问题

## 验收

```bash
bash scripts/ai-task-run.sh check T05 /tmp/ai-t05 --json /tmp/ai-t05-result.json
```

隐藏验收使用屏障同时启动大量 goroutine：库存 100 并发预占 1 必须恰好成功 100 次且余量 0；库存 10 并发预占 3 必须恰好成功 3 次且不出现负库存；并以 `go test -race` 运行。隐藏测试与参考解不随 `prepare` 提供。
