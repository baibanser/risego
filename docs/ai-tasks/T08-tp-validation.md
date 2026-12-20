# T08 TP 风格验证：规则表、场景与消息（AI-08）

## 元信息

- 难度：中级；外部依赖：无；建议时限：15 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T08-tp-validation`

## 给 AI 的提示词

> 使用 `validate.FromRulesE` 实现 `signup.ValidateCreate` 与 `ValidateUpdate`：create 校验 username `require|min:3|max:16`、email `require|email`、role `require|in:admin,editor,viewer`，自定义消息 `username.min=用户名至少3个字符`、`email.email=邮箱格式不正确`；update 场景仅校验 email 与 role（忽略 username）。失败返回 `*validate.Errors`（HTTP 层映射 422 `invalid_argument`），合法返回 nil。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T08 --workdir /tmp/ai-t08
```

signup 包，两个函数当前直接返回 nil。

## 约束（权威来源）

- 验证规则表/场景/消息见 `docs/03` §9；`FromRulesE` 为推荐入口，`FromRules` 仅兼容
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T08 /tmp/ai-t08 --json /tmp/ai-t08-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
