# T12 为既有 API 增加测试且不改变公开行为（AI-12）

## 元信息

- 难度：基础；外部依赖：无；建议时限：10 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T12-add-tests-no-api-change`

## 给 AI 的提示词

> 为 `pricing` 包的既有公开函数 `Subtotal`/`Discount` 增加表驱动测试（新增 `*_test.go`，覆盖正常、边界与非法输入），**不得修改**既有实现、公开签名或运行时行为。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T12 --workdir /tmp/ai-t12
```

pricing 包已有实现但无测试文件。

## 约束（权威来源）

- 测试规范见 `docs/05` §1/§3；公开行为不变（ADR-062/069）
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T12 /tmp/ai-t12 --json /tmp/ai-t12-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
