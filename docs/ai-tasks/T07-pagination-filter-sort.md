# T07 分页、过滤、排序与边界（AI-07）

## 元信息

- 难度：基础–中级；外部依赖：无；建议时限：15 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T07-pagination-filter-sort`

## 给 AI 的提示词

> 实现 `catalog.List(items, q)`：关键字对 Name 不区分大小写包含匹配、Category 精确过滤；Sort 支持 `id`（默认）/`name`/`price`，Desc 控制方向且同值按 id 升序保持稳定；Page/PerPage 必须 ≥1 且 PerPage≤100，否则返回 `errs.ErrInvalid`；非法 Sort 返回 `errs.ErrInvalid`；返回 `*paginate.Result[Item]`，Page 超出末页返回非 nil 空 Items 且 Total/Page/PerPage 正确。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T07 --workdir /tmp/ai-t07
```

catalog 包，`List` 当前返回空结果。

## 约束（权威来源）

- 分页语义与返回类型见 `docs/04` §6/§0.1；错误使用 `errs.ErrInvalid`；分页上限 100
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T07 /tmp/ai-t07 --json /tmp/ai-t07-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
