# RiseGo Framework

TP5.1 心智 × Go 强类型 × 显式依赖的 Web 框架。

- 显式装配，无全局容器（D03）：所有依赖经构造函数注入
- 错误包络统一：`{"code": ..., "message": ..., "data": ...}`
- PostgreSQL 驱动（ADR-035 单库收口）+ Redis 可选；orm 泛型仓储 + 软删除 + RBAC（ADR-013）
- 队列（PG/Redis）/ 调度 / 会话 / 缓存 / 邮件 / 存储（local；S3 独立 module）开箱即用

## 快速开始

```bash
go install github.com/baibanser/risego/cmd/rise@latest
rise new myapp --module myapp   # 默认 minimal（核心层）；--template api|web|admin 为生产/进阶模板
cd myapp && go mod tidy && go run . serve
curl http://localhost:8080/api/v1/healthz
```

分层入门（基础 minimal / 进阶 api|web|admin / 专业 opt-in）见 [快速开始](quickstart.md)；包级边界见 [架构边界与包层级](architecture-boundaries.md)。

AI 开发与验收：可运行示例矩阵见 [examples/README.md](https://github.com/baibanser/risego/blob/main/examples/README.md)，AI 开发任务集与验收脚本见 [AI 开发任务](ai-tasks.md)，正式结果台账见 [AI 任务结果台账](ai-task-ledger.md)（与真实采用台账 [adopters.md](adopters.md) 分开）。

详细文档见左侧导航（01–06 规范、模板系统、ADR、性能/安全清单）。

模板系统：[总览](template/README.md) · [专项设计](template/design.md)（ADR-022 已采纳；v1.6.0 已交付 M1–M4：语法层、布局继承、过滤器、`Globals`、开发错误页与 `view:check`/`view:list`）。

Starter 模板：`rise new myapp --template minimal|api|web|admin`（`minimal` 默认仅核心层；`api` 含 OTEL/Session/Redis/TokenAuth/CSRF/限流/Metrics；`web`/`admin` 含页面、`view` 与 `public/assets` 静态资源）。

## 版本

当前：v1.8.2（示例配置文档完善：blog-api config 全量配置项注释/数据库连接池与 JWT audience 配置；含 v1.8.1 DAST 修复与 v1.8.0 治理内容，ADR-062–072）：核心/可选/专业三层边界与默认路径、minimal 默认模板与多模块闭环、CRUD PUT/PATCH/UUID 主键与生成物集成测试/迁移接线、AI 任务集与首轮真实记录、真实组件生命周期联动与持续回归门禁；公开导出 API 兼容（api-surface 仅清理未导出接收者条目，无移除/改名/签名变更）。

历史：v1.7.16（CI MinIO 下载源修复、公开只读 API 与 OpenAPI 安全声明）。

历史：v1.7.15（能力缺口整改与第二轮复审修复，ADR-038/ADR-039：Starter 日志/Otel、队列指标与 once、Cron/游标去重、ORM 钩子/预加载/decimal、Session Flash、Cache 抖动/观测、OpenAPI Document、插件依赖排序、存储/邮件可靠性、Skills 16 个；修复 Flash 并发/CAS、ORM NULL、Cron 边界、队列认领、SMTP 阶段重试与文档漂移；api-surface 0 移除/0 签名变更、新增 62）。
文档随 `v*` tag 构建发布（`docs.yml`）；历史门禁基线快照见 `docs/snapshots/`
（仅 major 版本冻结，策略见[发布清单](release-checklist.md)）。
