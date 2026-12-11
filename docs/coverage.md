# 覆盖率基线（文档 05 §1 门禁 #1）

- 口径：`go test -coverpkg=./... -coverprofile=coverage.txt ./...`（跨包覆盖）
- 日期：2026-12-11（v1.0.2 后）

## 基线

- **阈值棘轮**：v1.1.2 起 53% → **v1.3.1 起 58%**（实测 58.3%；queue/migrate/session-db/cache-db/errors/locale/form/cli 等补测抬升）。
- 60% 目标依赖 QueryExecer 事务扩展（migrate/tx 的 SQLite 化前置），记为后续项。
- 核心包 ≥80% 为远期目标（docs/05 §1），随测试补齐逐步上调阈值。

## 已知低覆盖项与处置

| 包/文件 | 原因 | 处置 |
| --- | --- | --- |
| `queue`（0%）/`migrate`（0%）/`database/tx.go`（0%） | 逻辑由 **-tags integration** PG 集成测试覆盖（本地无 Docker 跳过），`-coverpkg` 不计入跳过的测试 | CI integration job 补 `GOFLAGS` 覆盖率输出（后续 minor） |
| `middleware/auth.go` | v1.0.2 时无测试 | ✅ v1.0.x 维护线已补（TokenAuth/RequirePermission/LoginRateLimit） |
| `internal/*`、`cmd/rise` | 工具程序，非核心交付 | 不设目标 |
| `examples/blog-api` | 示例，由 §13.5 #5 端到端覆盖 | 不设目标 |
| `middleware/auth.go` 修复项 | TokenAuth 401 状态映射缺陷 | ✅ 已修复（unauth 统一 401）+ 回归用例 |

## 结论

核心交付包（errs/cache/database 查询/orm/schema/session/middleware 大部分/validate/auth/crypt）
均 ≥70%，符合「先报告、后固化阈值」的既定路径（总纲 §13.5 #1）。
