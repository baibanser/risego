## 变更说明

- 背景/关联 Issue：
- 变更内容：

## 契约与兼容性

- [ ] 无公开 API 变更；或已新增 ADR（ADR 编号：）并更新 `api-surface.json`
- [ ] 新增公开包/符号/Option/Config 已归入 `docs/package-layers.json`（或 `symbol_exceptions`），附 ADR，默认行为不变（显式 opt-in），并同步文档/Skills/示例
- [ ] 未让 `internal/templates/{starter,crud}` 引入 core 以外的包；默认路径变更符合 `docs/04` §0.1
- [ ] 无 1.x BREAKING；如为 major 变更已说明迁移
- [ ] 行为变更已写入 `CHANGELOG.md` 升级说明
- [ ] 文档已同步（相关 `docs/`、`README.md`、`AGENTS.md`、`llms.txt`、相关 `.agents/skills`）

## 验证

- [ ] `gofmt -l .` 无输出
- [ ] `go vet ./...`
- [ ] `go test ./... -count=1` 与 `go test -race ./... -count=1`
- [ ] 涉及数据层/队列/缓存：已执行对应 `-tags integration` 测试或说明环境限制
- [ ] 涉及文档：`doctest -strict` 与 `mkdocs build --strict`（或 CI docs job）
- [ ] 新增/修改代码有回归测试（失败在修复前、通过于修复后）
