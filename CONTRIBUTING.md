# Contributing to RiseGo

感谢参与 RiseGo 开发。提交前请阅读本文件与 `AGENTS.md` / `AGENTS` 规则。

## 开发环境

- Go 最低版本 **1.27**（`go.mod` 声明 `go 1.27.0`）；CI 以 `1.27.x` 运行完整门禁。
- 克隆后运行基础检查：

```bash
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run ./internal/doctest -strict ./docs ./examples
go run ./internal/apisurface . api-surface.json && git diff --exit-code api-surface.json
```

- 集成测试需要真实依赖（不再自动启动容器）；通过环境变量配置，缺失时自动跳过：

```bash
export RISEGO_TEST_PG_DSN="postgres://user:pass@127.0.0.1:5432/risego?sslmode=disable"
export RISEGO_TEST_MYSQL_DSN="user:pass@tcp(127.0.0.1:3306)/risego?parseTime=true&loc=UTC"
export RISEGO_TEST_REDIS_ADDR="127.0.0.1:6379"
go test -tags integration ./... -count=1
```

## 设计与 API 规则

- 架构/分层约束见 `docs/02-总体架构设计规范.md`；依赖方向由 `depguard` 在 CI 检查。
- 任何公开 API、行为契约或分层规则变更必须先新增 ADR（`docs/adr/ADR-NNN-*.md`，编号不复用），并同步 `docs/adr/README.md`。
- 新增导出符号需运行 `go run ./internal/apisurface . api-surface.json` 登记；1.x 内禁止移除/改名导出符号或 BREAKING（见 ADR-031）。
- 行为变更需在 `CHANGELOG.md` 升级说明列出迁移方式。

## Pull Request 要求

- 变更聚焦、附带测试；bug 修复请补回归用例（修复前失败/修复后通过）。
- 本地通过 `gofmt`、`go vet`、目标包测试与 `-race`；涉及文档/API 的变更同步文档与 snapshot。
- 安全相关变更请参考 `SECURITY.md`（漏洞请走私密 Advisory，不要公开 Issue）。
- PR 模板见 `.github/PULL_REQUEST_TEMPLATE.md`；维护者按 CODEOWNERS 进行双人评审（分支保护在仓库设置中启用）。
