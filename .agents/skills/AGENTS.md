# Skills 维护规则（`.agents/skills/`）

本目录的 `SKILL.md` 是 AI 代理按任务读取的操作指引。根规则见 [AGENTS.md](../../AGENTS.md)，项目上下文入口见 [docs/ai-context.md](../../docs/ai-context.md)；若本文件与根规则冲突，以根规则与 `docs/01–06` 为准。

- 每个 Skill 必须包含：`适用版本：vX.Y.Z+（risego）`、`## 模块用途`、`## 正确 API`、`## 常见反例`、`## 参考`。
- **说明与可执行示例分离**：不可直接运行的示意/伪代码使用 ` ```text `；可执行 Go 示例使用 ` ```go ` 且必须是含 `package` 声明的完整可编译包（由 `doctest -strict` 编译）。禁止出现不可编译的 ` ```go ` 块或无语言围栏。
- Skills 中引用的框架公开包限定符号（`pkg.Symbol` / `pkg.Type.Method` / 接收者方法）必须存在于 `api-surface.json`（含 `storage/s3/api-surface.json`），不得引用已删除、未实现或规划中 API；说明规划能力时明确写“规划中/未实现”。
- 新增/修改公开 API 的默认路径、参数或返回值时，同步相关 Skill；默认路径以 `docs/04` §0.1 与相关 ADR 为准，不另立竞争入口。
- 新 Skill 目录需同步登记到 `docs/ai-context.md` 第 5 节与 `llms.txt`/入口文档。
- 修改本目录后运行：`go run ./internal/skillcheck -skills .agents/skills -surface api-surface.json,storage/s3/api-surface.json -version v2.1.1`、`go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills` 与 `go test ./internal/skillcheck ./cmd/rise -count=1`。
