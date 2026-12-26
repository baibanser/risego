# 泛型 ORM

适用版本：v2.1.0+（risego）

## 模块用途
列名覆盖 ADR-004；Hooks 显式注册；Find 未命中固定 errs.ErrNotFound。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
repo := orm.New[model.User](db)
u, err := repo.Find(ctx, 100) // 未命中 → errs.ErrNotFound
```

## v1.7.24 关键契约（写入与范围）
- 默认入口以 `docs/04-数据库与ORM设计规范.md` §0.1《默认路径总表（R5）》为唯一权威：模型 CRUD/列表默认 `Find`/`Query...Get/First/Paginate`；PUT 用 `UpdateFields`、PATCH 用 `Optional+PatchOf+UpdatePatch`、差异列用 `UpdateChanged`；`Save` 仅整模型全列保存，`UpdateByID` 仅白名单动态 map。
- 顶层读查询默认严格（ADR-086）：未声明 `Limit`/`Page`/`NoLimit` 构建期返回 `invalid_argument`（0 SQL）；无限读取显式 `NoLimit()`；`First`/`Value`/`Count`/`Paginate`/`CursorPaginate`/`Chunk` 默认放行；`Limit`/`Page`/`NoLimit` 混用为后调用者覆盖（ADR-058）；`orm.WithoutRequireQueryLimit[T]()` / `database.WithoutRequireQueryLimit()` 仅作 1.x 兼容逃生口恢复 `LIMIT 0` 安全空集（非无限读取），`WithRequireQueryLimit` 按传入顺序覆盖逃生口（ADR-064/086）。
- 分页 HTML（V2.0/ADR-076）：`paginate.Result[T].PageInfo(baseURL)` + `paginate.Links(PageInfo, opts...)`（`WithPageParam`/`WithPrevNextLabels`/`WithWindow`）只生成受控 `<ul class="pagination">`，默认页码窗口 ±2 并首尾页/省略号折叠、保留非页码查询参数并钳制越界页码，`BaseURL` 仅允许本地路径/查询（scheme/host/`//host`/编码斜杠混淆回退 `?page=N`）；仅该受信函数返回 `template.HTML`，`view` 不依赖 `paginate`。行锁 `ForUpdate`/`ForShare` 必须在事务 `tx.Table`/`orm.New[T](tx)` 内执行，非事务 `db.Table` 报 `invalid_argument`（ADR-094）。
- 声明式关系（默认，§5.7）：`orm.WithBelongsTo`/`orm.WithHasOne`/`orm.WithHasMany`/`orm.WithManyToMany` 注册 + 查询显式 `Preload("Field")`（或显式 `WithAutoPreload`）；`WithPreloader`/`Builder.With` 为独立命名预加载器；`Load*`/`Load*Str` 仅高级/非声明式逃生。启用租户的父仓储要求子仓储显式 `WithTenantColumn` 或 `WithTenantExempt`，ManyToMany 使用 `WithTenantManyToMany`/`WithGlobalManyToMany`（ADR-059）。
- TP5.1 旧库列名：`orm.WithTimestampColumns[T]("create_time", "update_time")` 与 `orm.WithDeletedAtColumn[T]("delete_time")` 是每个 `orm.New` 的 RepositoryOption（无全局配置）；事务内重绑同一仓储用 `repo.WithExecutor(tx)`（继承全部 RepositoryOption、Preload 子仓储列名继承与用户 `repo.Hooks()` 运行时钩子），避免重复传参；迁移用 `t.TimestampTZNow("create_time")`/`t.TimestampTZ("delete_time").Nullable()`，不要用 `Column.Default("now()")`/`Default("gen_random_uuid()")`（字符串会被加引号）。

## 查询/软删除/Scope 辅助（V2.0/ADR-077）
- `Builder.Value(ctx, col)` / `Builder.Column(ctx, col)`：单列提取（`Field` 是选列 SQL，不可混用）；`Value` 未命中 `errs.ErrNotFound`；`Column` 默认严格需显式 `Limit/Page/NoLimit`（缺失 `invalid_argument` 且 0 SQL；仅显式逃生口恢复 `LIMIT 0`），空结果返回非 nil 空切片。
- `Builder.Chunk(ctx, size, fn)`：主键 keyset 分块，默认严格下自身放行；不得与 `Limit/Page/NoLimit` 混用；显式排序仅允许主键单列 `Asc/Desc`；Join 下必须显式 `Field` 主表列（否则 `invalid_argument`）；`fn` 错误立即停止；不承诺跨块快照一致。
- `Builder.OnlyTrashed()`：仅软删除模型；替换 `deleted_at IS NULL` 为受保护 `IS NOT NULL`；与 `Unscoped` 互斥；`unscoped`/租户隔离仍生效。
- `Builder.Scope(scopes ...orm.Scope[T])`：普通 `func(*Builder[T])` 按序应用，nil 忽略，无反射/全局注册表。
- `Repository.ForceDelete(ctx, id)`：物理 `DELETE`（无 `deleted_at` 条件），租户 fail-closed；有 Hooks 时经 `Query(ctx).Unscoped().Where(pk,id).First` 加载目标；BeforeDelete 失败不删除、0 行 `errs.ErrNotFound`；普通 `Delete` 仍软删除。
- `database.QueryBuilder.ScopeWhereCompare(col, op, val)`：受保护 scope 比较（`=, <>, >, >=, <, <=`；nil 仅 `=`/`<>`），`WhereOr` 不能绕过。
- 软删除/写路径（ADR-099）：默认软删除位于受保护 scope，`WhereOr`/`WhereOrGroup`/`Scope` 无法绕过；`Unscoped()` 只移除软删除并保留租户；更新带本质读修饰写出时 `invalid_argument`；`Create` 仅补零值时间戳，`UpdateByID`/`UpdateByIDs` 的 `AfterUpdate` 读到与库一致的 `updated_at`。
- v2.1.3 数据层治理（ADR-100）：模型 `*float32`/`*float64` 同样按 D18 构造期拒绝；`CursorPaginate`/`Chunk` keyset 条件受保护且主键带表限定名（Join 无歧义）；软删除/恢复同步刷新 `updated_at`；软删除部分唯一索引的 Upsert 使用 Builder.UpsertWithOptions 显式冲突谓词（docs/04 §5.8）。
- v2.1.3 复审残余（ADR-101）：Join 下 `CursorPaginate`/`Chunk` 必须显式 `Field` 指定主表列（未显式选列 `invalid_argument`，避免 `SELECT *` 同名列覆盖主键与游标）；带钩子 `UpdateByIDs`/`DeleteByIDs` 对 UUID 大小写变体与 `[]byte` 主键入参按 SQL 语义归一匹配。

## 常见反例
金额字段 float（D18 直接报错）；Save 期望 upsert（零主键=插入否则全量更新）；忽略软删除过滤再自写 deleted_at 条件。复用同一个 `Builder` 做多分支（`Builder` 原地可变且绑定构造时 `ctx`，分支需重新 `repo.Query(ctx)` 或用 `orm.Scope[T]`）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-017）
```text
// Builder 透传（Join/JSON/Or 系/Upsert）；列表查询必须显式读取范围
items, _ := repo.Query(ctx).Join("post", database.On("user.id", "=", "post.user_id")).Limit(10).Get(ctx)
// 复合主键（schema）
t.PrimaryKey("role_id", "permission_id")
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./orm/... -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
