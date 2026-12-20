# T13 PostgreSQL 18 类型集成：ORM 往返与可空更新（AI-13）

## 元信息

- 难度：进阶；外部依赖：PostgreSQL（`RISEGO_TEST_PG_DSN`）；建议时限：25 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T13-pg18-orm-integration`

## 给 AI 的提示词

> 为 `pgstore.Store` 实现 `Save`（插入并回填 ID）、`Get`（未找到 `errs.ErrNotFound`）与 `SetNote`（仅更新 note 列，`note==nil` 写回 NULL，不改其他列）：通过 ORM 持久化 `Item` 的 `TEXT[]`、`JSONB`、`NUMERIC(38,18)` 文本、`TIMESTAMPTZ` 与可空文本，确保类型往返精确且 `UpdateFields` 投影更新。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T13 --workdir /tmp/ai-t13
```

pgstore 包，`Save/Get/SetNote` 当前为占位；隐藏验收会创建 `ai_t13_items` 表并要求真实 PostgreSQL。

## 约束（权威来源）

- ORM 类型映射与 `UpdateFields` 见 `docs/04` §3/§5、ADR-088；集成任务缺 `RISEGO_TEST_PG_DSN` 时 `check` 返回 2 阻塞
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T13 /tmp/ai-t13 --json /tmp/ai-t13-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
