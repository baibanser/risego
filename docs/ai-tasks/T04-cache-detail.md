# T04 详情缓存、单飞、失效与并发安全（AI-04）

## 元信息

- 难度：中级；外部依赖：无（使用 `cache/memory`）；建议时限：20 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T04-cache-detail`
- 对应示例：[blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md) 用户详情缓存

## 给 AI 的提示词

> 为 `Service.Get` 接入 `cache.Remember`：同一 key 并发未命中只调用一次 Backend（单飞），错误不得缓存；
> `Update`/`Delete` 成功后必须失效详情缓存，保证下一次 `Get` 读到新值或未找到；
> 绕过 Service 直接修改 Backend 后仍应命中旧缓存；全部操作在 `-race` 下安全。不得改变 `Backend` 接口。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T04 --workdir /tmp/ai-t04
```

seed 直接访问 Backend，未使用缓存。

## 约束（权威来源）

- 缓存读写规范、`cache.Remember` 防击穿与不缓存错误：[docs/05](../05-实施与质量验收规范.md)、[docs/04](../04-数据库与ORM设计规范.md) 与 `cache` 包文档
- 缓存 key 使用 `cache.Key`/`cache.MustKey` 规范化分段；写路径失效收口在 Service
- 错误统一 `*errs.Error`，不得用字符串比较判定错误

## 验收

```bash
bash scripts/ai-task-run.sh check T04 /tmp/ai-t04 --json /tmp/ai-t04-result.json
```

隐藏验收检查：重复 Get 命中缓存、绕过 Service 改 Backend 仍读缓存、Update/Delete 后失效、错误不缓存、并发单飞仅调用一次 Backend、并发读写删除无数据竞争。
隐藏测试与参考解不随 `prepare` 提供。
