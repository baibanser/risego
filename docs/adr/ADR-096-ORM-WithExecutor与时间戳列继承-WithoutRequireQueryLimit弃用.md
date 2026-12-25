# ADR-096：ORM WithExecutor 事务重绑与 Preload 时间戳列继承、WithoutRequireQueryLimit 正式弃用

- 状态：已采纳（Accepted，评审整改 P1）
- 日期：2026-12-25
- 实现状态：已实现（Implemented；代码、单测、`api-surface.json`、`docs/04`、`docs/migration/README.md`、Skills 与 `golangci-lint` 已同步）
- 影响文档：`orm/repository.go`、`orm/relations.go`、`database/db.go`、`database/query.go`、`stream.go`、`context.go`、`docs/package-layers.json`、`docs/migration/README.md`、`docs/04-数据库与ORM设计规范.md`、`api-surface.json`、`AGENTS.md`、`llms.txt`、`CHANGELOG.md`
- 关联 ADR：ADR-004、ADR-005、ADR-058、ADR-078、ADR-086

## 背景

目标评审与使用体验核查发现两处让 TP5.1 迁移用户与 AI 工具频繁踩坑的问题：

1. **事务内重绑仓储丢选项**：`orm.WithTP51Timestamps` 等选项只挂在 `modelOpts` 闭包上，`Repository` 不保留原始选项。用户进入 `db.Transaction` 后若要复用仓储惯例，只能 `orm.New[T](tx, ...)` 手工重新抄写全部 `RepositoryOption`；一旦漏抄 `WithTP51Timestamps`/`WithUUIDPK`/列名覆盖，就在事务内静默生成错误的列名 SQL。文档此前甚至要求“事务内重建仓储与子仓储 MUST 重复传入相同选项”，属于把实现负担转嫁给调用方。同样地，父仓储开启 `WithTP51Timestamps` 时，`Preload` 的子仓储（未显式传列选项）仍用 `created_at`/`deleted_at` 默认值生成子查询 SQL。
2. **名称严重误导的查询逃生口**：`database.WithoutRequireQueryLimit()`、`(*database.QueryBuilder).WithoutRequireQueryLimit()`、`orm.WithoutRequireQueryLimit[T]()` 从名字看像“取消 LIMIT 限制/不限行读取”，实际语义是恢复 1.x 的 `LIMIT 0` 安全空集（0 行结果），真正的取消限制方法是 `NoLimit()`。AI 工具尤其容易望文生义误用。

## 决策

1. **新增 `(*orm.Repository[T]).WithExecutor(exec database.Executor) *Repository[T]`**（纯增量公开方法，SemVer 兼容）：
   - `Repository` 保存构造时的 `opts` 副本与显式列标记；`WithExecutor` 用保存的 `opts` 调用 `New[T](exec, r.opts...)` 重建实例，完整继承 `WithTP51Timestamps`/`WithTimestampColumns`/`WithDeletedAtColumn`、`WithUUIDPK`、版本列、租户、Hooks 与关联声明。
   - 原仓储实例不被修改（可继续在事务外使用）；nil 接收者返回 nil。
2. **Preload 子仓储时间戳/软删除列名自动继承**：
   - 在 `prepareHasMany`、`preparePointerRelation`、`prepareManyToMany` 生成子加载闭包时，经 `inheritRelationTimestamps` 处理 `child.withExecDisabledAuto(repo.exec)` 的副本。
   - 仅当父仓储显式开启过非默认列选项（`WithTP51Timestamps`/`WithTimestampColumns`/`WithDeletedAtColumn`）时生效；子仓储自身显式指定过对应列的保持不变（显式优先）；子模型缺少对应时间/软删字段时不强塞覆盖；若继承后与模型已有列冲突（`parseMeta` 返回错误）则回退子仓储原列映射。只改 `withExecDisabledAuto` 的浅拷贝副本 `meta` 指针，不污染共享的 `metaCache`。
3. **`WithoutRequireQueryLimit` 三处正式标注 `// Deprecated:` GoDoc 并在迁移总表归类为 `deprecated`**：
   - 签名保持不变（v2.x 兼容，不删除）；go doc 明确“名称易被误读为取消行数限制，实际只恢复 LIMIT 0 空集”，引导使用 `NoLimit()`（不限行）或 `Limit`/`Page`（常规查询）。
   - 框架内部 `orm/query.go` 对同名 Builder 逃生口的委派加单行 `//nolint:staticcheck` 说明，确保仓库 `staticcheck SA1019` 全绿。
4. **GoDoc 顺手纠偏**：
   - `WithTemplates` 的 `Deprecated:` 说明去掉过时的“1.x 保留 / v2.0 清退候选”字样，改为 v2.x 保留兼容、后续 major 评审清退计划（保留 `Deprecated:` 标记以满足兼容守卫）。
   - `Context.Writer()` 补充 godoc：仅用于 `http.MaxBytesReader`/WrapHTTP 等适配包装参数，不可直接写响应体（绕过 D09 缓冲）。**复核修正**：评审曾怀疑 `Writer()` 是绕过缓冲的设计漏洞，核查发现 `middleware/timeout.go` 的 `http.MaxBytesReader(c.Writer(), ...)` 正是它的正当用途，故不标 Deprecated，改为清晰界定用途边界。

## 兼容性与影响

- 纯增量公开方法 `WithExecutor` 不破坏任何既有接口；`WithoutRequireQueryLimit` 仅增加 `Deprecated` 文档标记与 `api-surface.json` 元数据，运行时行为零变化。
- 关联预加载默认行为仅在“父非默认列选项 + 子未显式指定列”组合下变化（由原先错误生成父风格下不存在的 `created_at` 列改为正确的继承列名），属于缺陷修复性质的行为修正，已在 `CHANGELOG.md` `[Unreleased]` 中说明。
