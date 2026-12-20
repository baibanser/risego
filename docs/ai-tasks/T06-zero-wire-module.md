# T06 零接线模块与资源 CRUD 全生命周期（AI-06）

## 元信息

- 难度：中级；外部依赖：无（内存 Store）；建议时限：15 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T06-zero-wire-module`

## 给 AI 的提示词

> 为 `bookstore.Store` 补齐模块资源 CRUD 生命周期：`Create` 校验 title 非空并分配自增 ID；`Get` 未找到返回 `errs.ErrNotFound`；`Update` 完整替换并校验 `errs.ErrInvalid`；`Patch` 用 `orm.Optional` 三态（可通过 `IsSet()`/`IsNull()`/`Get()` 读取；未设置不改、`Some` 更新、非可空字段 `Null` 返回 `errs.ErrInvalid`、`Author` 为 `Null` 清空）；`Delete` 不存在返回 `errs.ErrNotFound`。不得改变公开签名。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T06 --workdir /tmp/ai-t06
```

bookstore 模块，无外部依赖；`Create/Get/Update/Patch/Delete` 当前为占位实现。

## 约束（权威来源）

- 实现三态 PATCH 与错误语义（`docs/03` §9、`docs/04` §0.1/§5）；使用 `errs` 哨兵错误与 `errors.Is`
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T06 /tmp/ai-t06 --json /tmp/ai-t06-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
