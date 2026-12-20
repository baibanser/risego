# 按任务指南

本页按开发任务组织入口，连接教程、规范与可运行示例；API 条款参考见 [`docs/reference/README.md`](../reference/README.md)，迁移与弃用见 [`docs/migration/README.md`](../migration/README.md)。默认路径唯一权威仍是 `docs/04-数据库与ORM设计规范.md` §0.1。

| 任务 | 推荐入口（从零到可用） | 示例 / 进阶 | 相关 Skill |
| --- | --- | --- | --- |
| 从零搭建并完成 CRUD + 分页 | [快速开始 §1](../quickstart.md) 五步：`rise new` → `make:resource` → `migrate` → `serve` → HTTP 创建/列表分页/详情/PUT/PATCH/DELETE | `examples/blog-api`、`examples/multi-module` | `risego-project`、`risego-orm` |
| 多模块与模块边界 | `rise make:module <name>`、`rise make:resource <Name> --dir <module>`；模块配置 `config/<module>.yaml`；跨模块接口注入/`app/common`（`docs/02` §8） | `examples/multi-module`；`rise doctor` 检查注册表 | `risego-project` |
| ORM 读写、分页、软删、查询辅助 | `docs/04` §0.1/§5/§5.10：`Repository/Builder`、`UpdateFields`/`Optional+PatchOf+UpdatePatch`/`UpdateChanged`、`Value/Column/Chunk/OnlyTrashed/ForceDelete/Scope` | `docs/04` 最小示例、`examples/blog-api` | `risego-orm`、`risego-database` |
| 关联查询与 N+1 预算 | `WithBelongsTo/WithHasOne/WithHasMany/WithManyToMany` + 显式 `Preload`（`docs/04` §5.7）；`Load*` 仅降级 | `examples/blog-api` 文章 `?include=author,comments`；预算测试见仓库 `orm/relation_budget_integration_test.go` | `risego-orm` |
| 验证（DTO 与 TP 兼容） | `validate:"..."` 主路径；迁移用 `tp:"..."`/`FromRulesE`；场景/消息用不可变 `RuleSet`；`unique`/`requireCallback` 经 `WithRule` 注入（`docs/03` §9） | `examples/blog-api` 校验、`docs/migration/tp51-to-risego.md` §4 | `risego-validation`、`risego-controller` |
| 路由、中间件、资源动作与 PATCH | `RouteOption`（`Use`/`RouteName`/`Where`）、`Router.Fallback`、资源 7 动作与可选 `Patch/Create/Edit`（`docs/03` §7、ADR-074） | `examples/blog-api/routes`；`routes` 生成物 | `risego-routing`、`risego-controller` |
| 模板页面、继承与分页输出 | 显式 `ctx.View` + `WithViewConfig`；L2 受限标签（`docs/template/`）；分页 HTML 用 `paginate.Links`（Web/Admin Starter 注册 `pagination`） | `examples/template`、`examples/blog-api/view` | `risego-controller` |
| Session / Cookie / 缓存 | Session 安全默认 + `Has/Delete/Pull/Clear`；`Context.SetCookie/ClearCookie` 安全默认；缓存用 `cache.Store` helper（`docs/03`、ADR-082） | `examples/blog-api` 详情缓存；`examples/idempotency` 状态机 | `risego-cache-session`、`risego-auth` |
| 队列、Outbox、调度与故障恢复 | 业务写 + `queue.DispatchTx` 同事务；普通任务 `DispatchDB`；Worker/调度独立进程与停机预算（`docs/queue-contract.md`、`docs/02` §4–§5） | `examples/blog-api` `post.summarize`、`examples/idempotency` | `risego-queue`、`risego-schedule`、`risego-deployment` |
| 配置、CLI 生成与诊断 | `config.Load[T]`（YAML+env，unknown/非法 fail-fast）；`rise make:resource/command/middleware`、`make:module`；`doctor`/`config:check`（`docs/02` §8、`docs/quickstart.md`） | `examples/multi-module` 独立配置；`docs/quickstart.md` 默认配置清单 | `risego-project`、`risego-deployment` |
| 测试与文档门禁 | 单测/集成/Race（`docs/05` §1）；文档示例由 `doctest -strict` 编译；Skills 由 `skillcheck` 校验 | `examples/README.md`、各示例 README 测试命令 | `risego-testing` |
| 用 AI 代理开发本仓库/应用 | [AI 项目上下文入口](../ai-context.md) → 首次阅读清单 → 对应 Skill | `docs/ai-tasks.md` / `docs/ai-task-ledger.md` | 全部 16 个 Skills |

> 所有示例与文档代码块由 CI 门禁（`doctest -strict`、`docs_consistency`、`skillcheck`、`api-surface`）校验；未实现能力不会出现在默认路径中。
