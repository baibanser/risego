# T10 模板 L1/L2 与分页输出（AI-10）

## 元信息

- 难度：中级；外部依赖：无；建议时限：20 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T10-template-l2-pagination`

## 给 AI 的提示词

> 实现 `page.Render(data)` 并用 `page/templates/page.html` + `page/templates/partials/badge.html` 渲染（测试在 page 包目录运行，模板目录为 `templates`，模板名 `page`）：使用 `switch/case/default` 根据 `status` 输出文案（`2|3` 必须输出 `已发布或归档`）、`present` + `volist` 输出 `items` 的 `name` 列表（保持自动转义，`<b>Go</b>` 应转义为 `&lt;b&gt;Go&lt;/b&gt;`）、`include file="partials/badge" var="count" value="5"` 引入徽标片段（片段输出带 `class="badge"` 且包含 `count=5` 的 span）；配置 `pagination` 模板函数（`paginate.Links`）渲染 `.Pagination`（输出含 `class="pagination"` 且保留查询参数 `q=go`）。不得使用 `raw`/`html` 绕过转义。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T10 --workdir /tmp/ai-t10
```

page 包，`Render` 当前返回空串，模板为占位。

## 约束（权威来源）

- 模板 L2/转义/分页见 `docs/template/`、`docs/04` §6 与 ADR-076
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T10 /tmp/ai-t10 --json /tmp/ai-t10-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
