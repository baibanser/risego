# RiseGo Framework

TP5.1 心智 × Go 强类型 × 显式依赖的 Web 框架。

- 显式装配，无全局容器（D03）：所有依赖经构造函数注入
- 错误包络统一：`{"code": ..., "message": ..., "data": ...}`
- PostgreSQL 驱动（ADR-035 单库收口）+ Redis 可选；orm 泛型仓储 + 软删除 + RBAC（ADR-013）
- 队列（PG/Redis）/ 调度 / 会话 / 缓存 / 邮件 / 存储（local；S3 独立 module）开箱即用

## 快速开始

```bash
go install github.com/baibanser/risego/cmd/rise@latest
rise new myapp --module myapp
cd myapp && go mod tidy && go run . serve
curl http://localhost:8080/api/v1/healthz
```

详细文档见左侧导航（01–06 规范、模板系统、ADR、性能/安全清单）。

模板系统：[总览](template/README.md) · [专项设计](template/design.md)（ADR-022 已采纳；v1.6.0 已交付 M1–M4：语法层、布局继承、过滤器、`Globals`、开发错误页与 `view:check`/`view:list`）。

Starter 模板：`rise new myapp --template api|web|admin`（web/admin 含页面、
`view` 与 `public/assets` 静态资源）。

## 版本

当前：v1.7.24（多模块与 ORM 开发体验专项整改，阶段一至三，ADR-058–061：模块路由/`--dir` 校验/原子生成/`make:module` 骨架/`examples/multi-module` 多模块示例；CRUD PUT 完整更新与 PATCH 三态 `Optional`/`:nullable` 校验链路；ORM 严格范围模式 opt-in、范围状态后调用覆盖、租户关系 fail-closed 与 ManyToMany 中间表租户过滤；四类关系/更新选型/N+1 示例升级为 doctest 可编译 Go 包与文档关键词守卫；api-surface 相对 v1.7.23 新增 8 个符号、0 移除/0 签名变更）。

历史：v1.7.16（CI MinIO 下载源修复、公开只读 API 与 OpenAPI 安全声明）。

历史：v1.7.15（能力缺口整改与第二轮复审修复，ADR-038/ADR-039：Starter 日志/Otel、队列指标与 once、Cron/游标去重、ORM 钩子/预加载/decimal、Session Flash、Cache 抖动/观测、OpenAPI Document、插件依赖排序、存储/邮件可靠性、Skills 16 个；修复 Flash 并发/CAS、ORM NULL、Cron 边界、队列认领、SMTP 阶段重试与文档漂移；api-surface 0 移除/0 签名变更、新增 62）。
文档随 `v*` tag 构建发布（`docs.yml`）；历史门禁基线快照见 `docs/snapshots/`
（仅 major 版本冻结，策略见[发布清单](release-checklist.md)）。
