# ADR-070：关联默认写法统一与 TP5.1 时间戳约定

- 状态：已采纳（v1.8.0）
- 日期：2026-12-19
- 影响文档：docs/04、docs/db-dialects.md、docs/en/orm.md、README、.agents/skills/risego-orm、schema 测试、cmd/rise/docs_consistency_test.go

## 背景

1. 关联文档/Skills 将声明式关系 `With*` + `Preload`、命名预加载器 `WithPreloader`/`Builder.With` 与旧 `Load*`/`Load*Str` 并列，未明确唯一默认写法；`WithHasOne`/`WithBelongsTo` 参数名（`parentFKField` 实际为父模型字段名、`relatedKeyCol` 为目标表列名）易被误读。
2. `docs/04 §2.1` 称 `WithTimestampColumns`/`WithDeletedAtColumn` 为“全局或按模型”，但实现仅提供按 `orm.New` 传入的 `RepositoryOption`；无全局配置，Schema Builder 也没有对应全局开关。
3. `docs/db-dialects.md` 声称 `Column.Default("now()"/"gen_random_uuid()")` 原样渲染，但实际 `Column.Default` 对非数字字符串加引号（仅 `TimestampTZNow`/`TimestampsTZ`/`SoftDeletesTZ` 输出裸函数默认值）。

## 决策

1. **关联默认写法（不改 1.x 签名、不新增别名）**：
   - `docs/04 §5.7` 以统一术语表说明默认声明式写法：`WithHasMany/WithHasOne/WithBelongsTo/WithManyToMany`（租户变体 `WithTenantManyToMany`/`WithGlobalManyToMany`）+ 显式 `Preload`（或仓储级 `WithAutoPreload` 显式开启）为默认入口；`field` 为父模型关系字段、`parentRefField` 为父模型 Go 字段名、`targetRefCol` 为目标表 DB 列名；`WithHasOne` 与 `WithBelongsTo` 查询内核相同，仅方向语义不同。
   - 命名预加载器 `WithPreloader`/`Builder.With` 作为独立命名空间；`Load*`/`Load*Str`/`LoadManyToMany*` 标为高级/非声明式逃生口，不再与默认入口并列。
   - `make:crud` 生成 BelongsTo 使用 `WithBelongsTo` + 显式 `Preload`（ADR-069）；README/docs/en/risego-orm Skill 引用 `docs/04 §0.1/§5.7`。
2. **TP5.1 时间戳/软删除约定**：
   - 明确 `orm.WithTimestampColumns`/`orm.WithDeletedAtColumn` 是每个 `orm.New` 单独传入的 `RepositoryOption`（无全局配置）；模型仍嵌入 `orm.Model`，仅列名映射改变；事务内重建/子仓储必须重复传入相同选项。
   - `docs/04 §2.1` 提供可编译的 TP 迁移示例：Schema 使用 `t.TimestampTZNow("create_time")`/`t.TimestampTZNow("update_time")`/`t.TimestampTZ("delete_time").Nullable()`（不使用 `Default("now()")`，因字符串会被引号化）；ORM repo 使用 `WithTimestampColumns` + `WithDeletedAtColumn` 显式 opt-in。
   - 默认列名保持 Laravel 风格 `created_at/updated_at/deleted_at`，不改变默认行为，不在 Starter/config 中增加全局开关。
   - 修正 `docs/db-dialects.md` 关于 `Column.Default` 函数默认值的错误表述；新增 schema 测试锁定 `TimestampTZNow` 渲染 `DEFAULT now()` 及 `Default("gen_random_uuid()")` 的当前语义。
   - Skills 补充 TP 迁移片段；docs_consistency 守卫关键术语与 per-repository 说明。

## 兼容性与影响

- 仅文档/测试/生成器跟随默认写法；不改 ORM 公开 API 与 `api-surface.json`。
- 生成器 BelongsTo 预加载行为见 ADR-069；`:nullable` 与 UUID 边界保持 ADR-069 记录。

## 测试覆盖

`docs/04` doctest 编译（TP 示例完整 `package` 块）；`schema/timestamp_default_test.go`、`schema/tp51_timestamps_test.go` 新增；`internal/scaffold/crud_fields_test.go`（WithBelongsTo + Preload）；`cmd/rise/docs_consistency_test.go`（§5.7/§2.1 关键词与默认写法守卫）；`go test ./schema ./orm -count=1`。
