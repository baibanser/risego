# T14 第二模块：依赖边界与同名冲突（AI-14）

## 元信息

- 难度：基础–中级；外部依赖：无；建议时限：15 分钟
- 任务夹具：`scripts/ai-tasks/testdata/T14-second-module-boundary-conflict`

## 给 AI 的提示词

> 为 `modreg.Registry` 实现显式模块注册与依赖检查：Register 校验模块名非空/BasePath 以 `/` 开头（否则 `errs.ErrInvalid`），重复模块名或已被占用的 BasePath 返回 `errs.ErrConflict` 且不污染注册表；CheckImport 禁止 import 其他已注册模块的 `/app/<other>/...` 内部包（返回 `errs.ErrInvalid`），允许自身模块、`/app/common/...` 与框架/第三方路径（注意模块路径中可能重复出现 `/app/` 段，应识别最后的 `/app/` 子路径）。

## 起点

```bash
bash scripts/ai-task-run.sh prepare T14 --workdir /tmp/ai-t14
```

modreg 包，`Register`/`CheckImport` 当前为空实现。

## 约束（权威来源）

- 多模块边界/跨模块依赖与冲突报错见 `docs/02` §8、ADR-068/073/085
- 不修改无关公开 API；错误使用 `errs` 哨兵与 `errors.Is`；不得以跳过隐藏测试/禁用 race 规避验收。

## 验收

```bash
bash scripts/ai-task-run.sh check T14 /tmp/ai-t14 --json /tmp/ai-t14-result.json
```

隐藏验收测试覆盖本任务提示词中的契约（含边界/错误分支），由 `check` 临时注入并执行 `gofmt`/`go vet`/`go build`/`go test`/`go test -race`。隐藏测试与参考解不随 `prepare` 提供；未运行/环境阻塞不计通过，不写入正式台账。
