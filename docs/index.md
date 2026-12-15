# RiseGo Framework

TP5.1 心智 × Go 强类型 × 显式依赖的 Web 框架。

- 显式装配，无全局容器（D03）：所有依赖经构造函数注入
- 错误包络统一：`{"code": ..., "message": ..., "data": ...}`
- PostgreSQL / MySQL / Redis 驱动；orm 泛型仓储 + 软删除 + RBAC（ADR-013）
- 队列（PG/Redis）/ 调度 / 会话 / 缓存 / 邮件 / 存储（local；S3 独立 module）开箱即用

## 快速开始

```bash
go install github.com/baibanser/risego/cmd/rise@latest
rise new myapp --module myapp
cd myapp && go mod tidy && go run . serve
curl http://localhost:8080/api/v1/healthz
```

详细文档见左侧导航（01–06 规范、模板系统、ADR、性能/安全清单）。

模板系统：[总览](template/README.md) · [专项设计](template/design.md)（ADR-022 已采纳；v1.6.0 工作树已实现 M1–M4，待发布）。

Starter 模板：`rise new myapp --template api|web|admin`（web/admin 含页面、
`resources/view` 与 `public/assets` 静态资源）。

## 版本

当前：v1.5.0（生态基础：插件机制 / S3 驱动 / Skills 门禁 / Starter 模板）。
文档随 `v*` tag 构建发布（`docs.yml`）；历史门禁基线快照见 `docs/snapshots/`
（仅 major 版本冻结，策略见[发布清单](release-checklist.md)）。
