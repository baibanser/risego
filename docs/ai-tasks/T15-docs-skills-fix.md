# T15 文档/示例/Skills 缺陷修复（不改公开 API）（AI-15）

## 元信息

- 难度：基础；外部依赖：无；建议时限：10 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T15-docs-skills-fix`

## 给 AI 的提示词

> 修复 `README.md` 与 `SKILL.md` 中的过时/错误指引，使其与当前推荐 API 一致，**不得修改** `docdemo.API()` 的公开签名与行为：README 应说明 `WithViewConfig` 为首选（`WithTemplates` 已 Deprecated 且互斥）、`make:resource` 为主入口（`make:crud` 为兼容别名）、`FromRulesE` 为推荐验证入口（`FromRules` 仅迁移）；SKILL 应改为 `With*`+`Preload` 声明式关联、PUT 用 `UpdateFields`、版本声明 `v2.0.0+`，不再推荐 `LoadHasMany`/`UpdateByID`。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T15 --workdir /tmp/ai-t15
```

README.md 与 SKILL.md 含旧版/误导入口；docdemo.go 为稳定 API。

## 约束（权威来源）

- 文档/Skills 口径见 `docs/ai-context.md`、`docs/migration/README.md`、`docs/04` §0.1/§5.7，ADR-072/089/090
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T15 /tmp/ai-t15 --json /tmp/ai-t15-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
