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
`resources/view` 与 `public/assets` 静态资源）。

## 版本

当前：v1.7.10（PostgreSQL 单库收口，ADR-035，BREAKING：移除 MySQL/SQLite 适配器与 Dialect 抽象，依赖面缩减，测试改为隔离 schema 的本地 PostgreSQL；修复 PostgreSQL uuid 映射与 session SaveVersion 参数编号）。
文档随 `v*` tag 构建发布（`docs.yml`）；历史门禁基线快照见 `docs/snapshots/`
（仅 major 版本冻结，策略见[发布清单](release-checklist.md)）。
