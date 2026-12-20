# RiseGo Framework

TP5.1 心智 × Go 强类型 × 显式依赖的 Web 框架。

- 显式装配，无全局容器（D03）：所有依赖经构造函数注入
- 错误包络统一：`{"code": ..., "message": ..., "data": ...}`
- PostgreSQL 驱动（ADR-035 单库收口）+ Redis 可选；orm 泛型仓储 + 软删除 + RBAC（ADR-013）
- 队列（PG/Redis）/ 调度 / 会话 / 缓存 / 邮件 / 存储（local；S3 独立 module）开箱即用

## 快速开始

```bash
go install github.com/baibanser/risego/v2/cmd/rise@latest
rise new myapp --module myapp   # 默认 minimal（核心层）；--template api|web|admin 为生产/进阶模板
cd myapp && go mod tidy && go run . serve
curl http://localhost:8080/api/v1/healthz
```

分层入门（基础 minimal / 进阶 api|web|admin / 专业 opt-in）见 [快速开始](quickstart.md)；包级边界见 [架构边界与包层级](architecture-boundaries.md)。

AI 开发与验收：先读 [AI 项目上下文入口](ai-context.md)（首次阅读清单、使用/贡献路径、稳定 API/禁止项/验证命令）；可运行示例矩阵见 [examples/README.md](https://github.com/baibanser/risego/blob/main/examples/README.md)，AI 开发任务集与验收脚本见 [AI 开发任务](ai-tasks.md)，正式结果台账见 [AI 任务结果台账](ai-task-ledger.md)（与真实采用台账 [adopters.md](adopters.md) 分开）。

文档导航：按任务开发看 [按任务指南](guides/README.md)，查 API 条款看 [参考手册](reference/README.md)，从 TP5.1/v1.x 升级看 [迁移与弃用](migration/README.md)；各规范全文见左侧导航（01–06 规范、模板系统、ADR、性能/安全清单）。

模板系统：[总览](template/README.md) · [专项设计](template/design.md)（ADR-022 已采纳；v1.6.0 已交付 M1–M4：语法层、布局继承、过滤器、`Globals`、开发错误页与 `view:check`/`view:list`）。

Starter 模板：`rise new myapp --template minimal|api|web|admin`（`minimal` 默认仅核心层；`api` 含 OTEL/Session/Redis/TokenAuth/CSRF/限流/Metrics；`web`/`admin` 含页面、`view` 与 `public/assets` 静态资源）。

## 版本

当前：v2.0.0（V2.0 主版本：TP5.1 体验对齐、模块路径 /v2 与 17 项签名兼容裁决；默认严格查询范围、minimal 配置收敛、多模块/Quick Start CRUD 分页、验证 tp 兼容层与实例验证器、模板 L2/分页、Session/Cookie、CLI 生成器、AI 任务集 T01–T15；公开导出 API 相对 v1.8.2 为 0 移除/17 签名变更 major BREAKING，ADR-092 放行；强隔离 AI 复跑与外部采用仍待完成）。

历史：v1.7.16（CI MinIO 下载源修复、公开只读 API 与 OpenAPI 安全声明）。

历史：v1.7.15（能力缺口整改与第二轮复审修复，ADR-038/ADR-039：Starter 日志/Otel、队列指标与 once、Cron/游标去重、ORM 钩子/预加载/decimal、Session Flash、Cache 抖动/观测、OpenAPI Document、插件依赖排序、存储/邮件可靠性、Skills 16 个；修复 Flash 并发/CAS、ORM NULL、Cron 边界、队列认领、SMTP 阶段重试与文档漂移；api-surface 0 移除/0 签名变更、新增 62）。
文档随 `v*` tag 构建发布（`docs.yml`）；历史门禁基线快照见 `docs/snapshots/`
（仅 major 版本冻结，策略见[发布清单](release-checklist.md)）。
