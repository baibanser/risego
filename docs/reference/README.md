# 参考手册索引

本页是 API/规范的参考入口，与**教程/任务指南**（[`docs/quickstart.md`](../quickstart.md)、[`docs/guides/README.md`](../guides/README.md)、[`docs/ai-context.md`](../ai-context.md)）分离：教程给操作步骤与示例，参考页给权威条款与稳定边界。

## 1. 规范（权威条款）

- [产品需求与总体规划](../01-产品需求与总体规划.md)
- [总体架构设计规范](../02-总体架构设计规范.md)
- [API 设计规范](../03-API设计规范.md)（路由/请求响应/验证/错误/模板/CLI 契约）
- [数据库与 ORM 设计规范](../04-数据库与ORM设计规范.md)（§0.1 默认路径总表、§5 关联/查询、§7 事务）
- [实施与质量验收规范](../05-实施与质量验收规范.md)（测试/CI/验收资产与命令）
- [错误模型与错误码规范](../06-错误模型与错误码规范.md)

## 2. 机器事实源与契约

- `api-surface.json`、`storage/s3/api-surface.json`：公开稳定 API 清单（机器事实源，位于仓库根）
- [`docs/package-layers.json`](../package-layers.json) / [架构边界与包层级](../architecture-boundaries.md)：Core/Optional/Professional 分层与新增抽象准入
- [队列契约](../queue-contract.md)：Delivery、Outbox、重试/租约与可观测
- [幂等规范](../idempotency.md)：幂等键状态机、CAS、事务边界
- [数据库方言契约](../db-dialects.md)：PostgreSQL-only 类型/能力边界
- [模板参考](../template/README.md)：语法、布局、函数/过滤器、错误码与 TP5.1 对照
- [安全清单](../security-checklist.md)、[可观测性](../observability.md)、[性能](../performance.md)
- [ADR 索引](../adr/README.md)：已采纳决策与默认行为裁决

## 3. 教程、指南与示例（非条款）

- [快速开始](../quickstart.md)（分层入门与完整 CRUD 五步）
- [按任务指南](../guides/README.md)（按业务任务选入口）
- [迁移与弃用](../migration/README.md)（TP5.1/v1.x 迁移与集中弃用表）
- `examples/README.md` 示例矩阵（可运行示例与命令，位于仓库 `examples/`）
- [AI 项目上下文](../ai-context.md) / [AI 开发任务](../ai-tasks.md) / [AI 结果台账](../ai-task-ledger.md)

> 教程/指南中的示例若与规范条款冲突，以 `docs/01–06` 与 ADR 为准并回修指南；改动公开能力必须补 ADR、测试、`api-surface.json` 与文档/示例同步。
