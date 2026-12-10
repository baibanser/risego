# Changelog

本项目遵循 SemVer；v0.x 期间 minor 允许破坏性变更，需在此标注 `BREAKING` 与迁移说明。

## [Unreleased]

### Added（v0.1.0 / M1 垂直切片）

- `errs`：第 0 层错误包（ADR-001）——`*errs.Error`、8 个框架哨兵、组件哨兵、`NewError/Wrap/WithMeta/WithCause`，`Is` 按业务码比较。
- 根包 `risego`：`Handler func(ctx *Context) error`（D09）、`Context`（池化、Bind、强类型读取器、兼容层 `Input/All/Only/Except`，ADR-006）、缓冲响应与默认包络 `{"code","message","data"}`、`DefaultErrorHandler` 映射（422/4xx/499/504/500）、`Router/Group`（ServeMux 适配、`:id` 归一化、注册期冲突 panic）、`App`（Use/Routes/Run/优雅停机雏形）。
- `middleware`：`Recover`、`RequestID`、`AccessLog`、`WrapHTTP`。
- `validate`：D08——validator/v10 权威路径 + TP 字符串规则适配器 `FromRules`（require/min/max/email/url/in），共用 `*validate.Errors`。
- `database`：pgxpool 连接、`Executor`/`Tx`（显式传参 D10、panic 回滚重抛、40001 重试）、QueryBuilder（Where/WhereOr/WhereIn/WhereNull/WhereLike/WhereBetween/Field/OrderBy/Limit/NoLimit/Page/Get/First/Value/Count/Insert/InsertGetID/Update/Delete/AllowFullTable；标识符白名单 + 引号包裹；空 `WhereIn` → `1=0`；`Limit<=0` 报错（ADR-005）；`RETURNING id`）。
- `internal/doctest`：文档 Go 代码块编译门禁（总纲 §13.6），首批 4 块可编译示例。
- `examples/blog-api`：`/api/v1/users` 三条路由端到端示例 + schema.sql。

### 文档（M0 冻结产物随本版本入库）

- 文档 01–06 初稿、ADR-001…006、`docs/adr/README.md` 索引。
