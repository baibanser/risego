# T03 关联列表查询与 N+1 预算（AI-03）

## 元信息

- 难度：中级；外部依赖：PostgreSQL；建议时限：30 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T03-relation-list`
- 对应示例：[blog-api](https://github.com/baibanser/risego/blob/main/examples/blog-api/README.md)（`GET /api/v1/posts?include=author,comments`）

## 给 AI 的提示词

> 重写 `Service.List`：返回分页文章时加载作者 `Author`（BelongsTo）与评论 `Comments`（HasMany），
> 使用 ORM 声明式关系与显式 `Preload`，不能在循环里逐条查询；分页大小为 N 时读查询总数必须保持常数级（数据 + 每个关联各一次），
> 缺失作者不 panic，`orm.TrackNPlusOne` 不得报告可疑查询。保持 `List` 签名与分页结果语义。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T03 --workdir /tmp/ai-t03
```

seed 已有关系字段与模型，但 `List` 逐条查询作者且没有加载评论。

## 约束（权威来源）

- 声明式关系 + 显式 `Preload`（默认路径）：[docs/04 §0.1](../04-数据库与ORM设计规范.md)、[docs/04 §5.7](../04-数据库与ORM设计规范.md)
- 关系加载与 N+1 观测：`orm.WithBelongsTo`/`WithHasMany`、`orm.TrackNPlusOne`（见示例与 Skills）
- 关系字段必须 `db:"-"`，不得成为数据库列

## 验收

```bash
export RISEGO_TEST_PG_DSN='postgres://root:root@localhost:5432/risego_gov_test?sslmode=disable'
bash scripts/ai-task-run.sh check T03 /tmp/ai-t03 --json /tmp/ai-t03-result.json
```

隐藏验收检查：作者/评论内容正确、缺失作者为 nil 且不 panic、分页含两个关联时读查询数不超过 3 且无 N+1 可疑组。
隐藏测试与参考解不随 `prepare` 提供。
