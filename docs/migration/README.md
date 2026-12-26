# 迁移与弃用总览

本页集中列出迁移指南、已弃用/兼容入口与清理计划。新代码只使用 `docs/04` §0.1 的默认路径、`api-surface.json` 中的稳定入口与 `docs/ai-context.md` 的推荐写法。

## 1. 迁移指南

| 指南 | 适用对象 | 内容 |
| --- | --- | --- |
| [ThinkPHP 5.1 → RiseGo](tp51-to-risego.md) | 从 TP5.1 迁移的团队 | 心智模型/装配/路由/验证/ORM/模板/Session/Cookie/CLI 对照、代码示例与检查清单 |
| [v1.x → v2.0](v1-to-v2.md) | 既有 RiseGo v1.x 项目 | 模块路径 `/v2`/导入迁移、默认严格查询范围、minimal 配置收敛、路由/资源/验证/模板/时间戳/CLI 变化与升级检查清单 |
| [ThinkPHP 5.1 模板对照](../template/migration-thinkphp51.md) | 仅迁移模板语法的页面项目 | 标签/属性/过滤器逐项对照（含 L2 子集与 `defined` 替代） |

## 2. 弃用、兼容与逃生口（集中可查）

| 入口 | 状态 | 新代码替代 / 边界 |
| --- | --- | --- |
| `risego.WithTemplates` | **Deprecated**（v2.x 保留维持兼容；后续 major 评审清退计划） | `risego.WithViewConfig`；二者互斥（同时设置启动失败）；仅手工装配/旧代码兼容 |
| `validate.FromRules` | 兼容（Deprecated 定位） | `validate.FromRulesE`（返回错误）或 `validate:"..."`/`tp:"..."` 标签；`FromRules` 未知规则仍 panic |
| `ctx.Input` / `ctx.All` / `ctx.Only` / `ctx.Except` | 旧 TP 迁移兼容 | `ctx.Bind(&dto)` + DTO 标签 / 强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID`） |
| `orm.Load*` / `Load*Str` / `LoadManyToMany*` | 高级/非声明式逃生口 | `WithBelongsTo/WithHasOne/WithHasMany/WithManyToMany` + 显式 `Preload`；批量 IN 查询避免 N+1 |
| `Repository.UpdateByID` / `UpdateByIDs` | 进阶 map 路径 | PUT 用 `UpdateFields`；PATCH 用 `orm.Optional`+`PatchOf`+`UpdatePatch`；差异列用 `UpdateChanged` |
| `make:crud` | 兼容别名 | 主入口 `rise make:resource`（同实现/同参数） |
| `--auth=none` | 仅本地原型（`doctor --security` 告警） | 默认 `--auth=required` + `routes.RequireAuth`；生产禁止使用 |
| `database.WithoutRequireQueryLimit` / `WithoutRequireQueryLimit` / `orm.WithoutRequireQueryLimit` | **Deprecated**（名称误导：仅恢复顶层 `LIMIT 0` 空集，不是无限读取） | 显式 `Limit/Page/NoLimit`；无限读取仅显式 `NoLimit()`；嵌入子查询/CTE/UNION 分支不放宽 |
| `Repository.ForceDelete` / `OnlyTrashed` / `Unscoped` | 稳定显式辅助（非默认） | 普通 `Delete` 仍软删除；物理删除仅显式 `ForceDelete`（触发 Hooks/租户 fail-closed） |
| `WithRequireQueryLimit` / `RequireQueryLimit` | 稳定（显式要求严格，默认行为） | 可覆盖 `WithoutRequireQueryLimit`；新项目无需显式传 |
| `auth.SetCanFunc` / `auth.Can` / `middleware.RequirePermission` | 旧 RBAC 兼容/禁用新代码 | 使用 `auth/rbac` 与 `middleware.RequirePermissionWithPolicy(policy, ...)`（非 nil 策略） |
| `middleware.RequirePermissionWithPolicy(nil)` | 禁用（nil 回退旧策略） | 传入显式策略（如 `auth.DefaultPolicy()`） |
| `rbac.NewStoreWithCache` | Deprecated/受限（单实例，共用同一 Store） | 多实例用 `rbac.NewStore` 实时查库 |
| `queue.Backend.Complete` / `Fail` | Deprecated/受限底层接口 | 使用 `queue.Worker` + 驱动标准实现 |
| `plugin` 包 | 实验性（v2.x 内同样受 SemVer/`apicheck` 门禁冻结；`experimental` 仅表示接口设计可能在未来 major 调整） | 生产谨慎；保持独立边界 |
| `WithTemplates` 清退计划 | Deprecated 维持；后续 major 评审清退计划 | v2.x 内保持兼容不删除；当前只允许迁移说明/旧代码引用，不进入新示例 |

> `docs/adr/ADR-072`（WithTemplates 清退定位）、`ADR-062`（默认入口/准入）、`ADR-081`（文档能力证据门禁）、`ADR-089`（AI 上下文）为上述边界的裁决来源；与 ADR 冲突处以 ADR 为准并回修本页。
