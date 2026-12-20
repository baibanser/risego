# 模板维护规则（`internal/templates/`）

本目录是 `rise new` / 生成器模板。根规则见 [AGENTS.md](../../AGENTS.md)，分层与资源配置约定见 [docs/architecture-boundaries.md](../../docs/architecture-boundaries.md) §2.1 与 [docs/ai-context.md](../../docs/ai-context.md)；冲突时以根规则与 `docs/01–06` 为准。

- 所有 `.go.tmpl` 只允许 import **core** 包（`command` 模板仅可额外使用 `github.com/spf13/cobra`）；不得 import optional/professional 包；Starter 模板传递闭包必须零 optional/professional（`internal/archcheck/closure_test.go` 守卫）。
- Starter 分层（ADR-067/087）：`minimal` 只生成并读取 `config/database.yaml` 与最小 `.env.example`，不初始化租户/认证/Redis/OTEL 等生产或专业设施；`api`/`web`/`admin` 保留完整七件套配置模板与对应环境变量示例。`starter` 基础层新增/修改配置模板时同步 `internal/scaffold/scaffold.go` 的 minimal 过滤与 `template_files_test.go`。
- 模板只输出可编译、可运行的骨架；不引入运行时扫描、`init()` 自动注册或全局容器；`bootstrap/app.go` 是唯一显式装配点，模块接线经显式生成的 `bootstrap/modules_gen.go`/`app/<module>/module.go`。
- 默认路径/生成物变化必须同步契约测试、`docs/quickstart.md`、Starter README、示例与 CHANGELOG；新增公开能力先有 ADR。
- 修改模板后至少运行：`go test ./internal/archcheck ./internal/scaffold -run 'TestTemplatesImportCoreOnly|TestStarterTemplateClosureHasNoOptionalOrProfessional|TestMinimalTemplateConfigSubsetAndBoundaries|TestStarterTemplatesConfigFilesMatchBootstrapAndYAML' -count=1`；并尝试 `go test ./... -count=1`（沙箱拦截 `.env.example` 写入时如实记录，不标通过）。
