# T11 TP5.1 旧库迁移：时间戳、验证、模板（AI-11）

## 元信息

- 难度：中级–进阶；外部依赖：无（内存/DDL 生成）；建议时限：20 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T11-tp51-legacy-migration`

## 给 AI 的提示词

> 完成旧库迁移三件事：`legacy.SchemaSQL()` 使用 `schema.TP51TimestampsTZ` 生成 `legacy_orders` 表（`create_time/update_time/delete_time`，不得出现 `created_at/updated_at/deleted_at`）；`legacy.Validate` 用 `FromRulesE` 校验 title `require|max:64` 与 email `require|email`；`legacy.Render(data)` 用 `legacy/templates/page.html` 的 `present/notpresent` 实现登录态/游客态：数据为 `map[string]any`，`nickname` 存在时输出包含自动转义后昵称的登录态（不得输出 `游客`），无 `nickname` 时输出包含 `游客` 的游客态；测试在 legacy 包目录运行，模板名 `page`。不得改变公开签名。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T11 --workdir /tmp/ai-t11
```

legacy 包，三个函数均为占位。

## 约束（权威来源）

- TP5.1 时间戳预设见 ADR-078/`docs/04` §2.1；验证见 `docs/03` §9；模板 present/notpresent 见 `docs/template/conditions.md`
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T11 /tmp/ai-t11 --json /tmp/ai-t11-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
