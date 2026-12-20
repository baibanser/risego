# T09 路由选项、Fallback、Where 与 PATCH 分流（AI-09）

## 元信息

- 难度：中级；外部依赖：无；建议时限：20 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T09-route-options-patch`

## 给 AI 的提示词

> 实现 `routes.NewApp()`：全局中间件设置响应头 `X-Global: 1`；`GET/PATCH/PUT /items/{id}` 使用 `RouteOption` 路由级中间件设置 `X-Route: 1` 与 `Where("id", \d+)`（不匹配返回 404 且不进 Handler）；`PATCH` 走 patch 处理器返回 JSON 包络 data 含 `handler=patch,id,title`，`PUT` 走 update 处理器返回 `handler=update,id,title`（从 JSON body 读 title 并回显）；`Fallback` 返回 404 `not_found` 包络，路径命中但方法不符仍为 405。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T09 --workdir /tmp/ai-t09
```

routes 包，`NewApp` 当前返回空 App。

## 约束（权威来源）

- 路由选项/顺序/Fallback/Where 见 `docs/03` §7 与 ADR-074；PATCH 优先 Patch 回退 Update 见 ADR-074/079
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T09 /tmp/ai-t09 --json /tmp/ai-t09-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
