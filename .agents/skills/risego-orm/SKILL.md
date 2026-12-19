# 泛型 ORM

适用版本：v1.8.1+（risego）

## 模块用途
列名覆盖 ADR-004；Hooks 显式注册；Find 未命中固定 errs.ErrNotFound。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
repo := orm.New[model.User](db)
u, err := repo.Find(ctx, 100) // 未命中 → errs.ErrNotFound
```

## v1.7.24 关键契约（写入与范围）
- 默认入口以 `docs/04-数据库与ORM设计规范.md` §0.1《默认路径总表（R5）》为唯一权威：模型 CRUD/列表默认 `Find`/`Query...Get/First/Paginate`；PUT 用 `UpdateFields`、PATCH 用 `Optional+PatchOf+UpdatePatch`、差异列用 `UpdateChanged`；`Save` 仅整模型全列保存，`UpdateByID` 仅白名单动态 map。
- 顶层读查询未声明 `Limit`/`Page`/`NoLimit` 默认渲染 `LIMIT 0` 返回安全空集（ADR-005/ADR-045）；无限制读用 `NoLimit()`，或启用 `database.WithRequireQueryLimit()` / `orm.WithRequireQueryLimit[T]()` 在构建期返回 `invalid_argument`（ADR-058/ADR-064）；`Limit`/`Page`/`NoLimit` 混用为后调用者覆盖。Starter 新项目默认启用严格模式。
- 声明式关系（默认，§5.7）：`orm.WithBelongsTo`/`orm.WithHasOne`/`orm.WithHasMany`/`orm.WithManyToMany` 注册 + 查询显式 `Preload("Field")`（或显式 `WithAutoPreload`）；`WithPreloader`/`Builder.With` 为独立命名预加载器；`Load*`/`Load*Str` 仅高级/非声明式逃生。启用租户的父仓储要求子仓储显式 `WithTenantColumn` 或 `WithTenantExempt`，ManyToMany 使用 `WithTenantManyToMany`/`WithGlobalManyToMany`（ADR-059）。
- TP5.1 旧库列名：`orm.WithTimestampColumns[T]("create_time", "update_time")` 与 `orm.WithDeletedAtColumn[T]("delete_time")` 是每个 `orm.New` 的 RepositoryOption（无全局配置，事务内/子仓储需重复传入）；迁移用 `t.TimestampTZNow("create_time")`/`t.TimestampTZ("delete_time").Nullable()`，不要用 `Column.Default("now()")`/`Default("gen_random_uuid()")`（字符串会被加引号）。

## 常见反例
金额字段 float（D18 直接报错）；Save 期望 upsert（零主键=插入否则全量更新）；忽略软删除过滤再自写 deleted_at 条件。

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
