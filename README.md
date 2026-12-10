# RiseGo Framework

> A ThinkPHP-inspired Go Web Framework

面向商业应用的 Go 全栈开发框架：让 ThinkPHP 5.1 开发者沿用既有心智模型，同时获得 Go 的类型安全、并发模型与工程化能力。

- 模块路径：`github.com/baibanser/risego`
- 最低 Go 版本：1.24（D15）
- 许可证：MIT
- 状态：**v0.9.0（M7 CLI 与生成器）**：`rise new/make:crud`（实测 2.4s 全流程）、应用内置子命令（serve/migrate/queue:work/route:list/...）、doctor；M8 生产化待并入 v0.9.0

## 文档

| 编号 | 文档 | 状态 |
| --- | --- | --- |
| 00 | 《RiseGo Framework 建设方案》（总纲，仓库外工作区） | v1.0 已冻结 |
| 01 | [产品需求与总体规划](docs/01-产品需求与总体规划.md) | M0 初稿 |
| 02 | [总体架构设计规范](docs/02-总体架构设计规范.md) | M0 初稿 |
| 03 | [API 设计规范](docs/03-API设计规范.md) | M0 初稿（47 个签名全部已定） |
| 04 | [数据库与 ORM 设计规范](docs/04-数据库与ORM设计规范.md) | M0 初稿 |
| 05 | [实施与质量验收规范](docs/05-实施与质量验收规范.md) | M0 初稿 |
| 06 | [错误模型与错误码规范](docs/06-错误模型与错误码规范.md) | M0 初稿 |
| — | [ADR 索引](docs/adr/README.md)（ADR-001…006） | 已采纳 |

## 设计原则速览

1. 基于 Go 标准库 `net/http`（Go 1.22+ `ServeMux` 模式路由），不依赖第三方 Web 框架。
2. 无全局容器、无 Facade：依赖在 `bootstrap` 启动期显式装配。
3. PostgreSQL 首发（pgx/v5）；事务显式传参，不通过 ctx 隐式携带。
4. 泛型 ORM（自研，基于 pgx），反射仅用于结构体→列映射且结果缓存。
5. 错误模型：`errs.Error` 业务码与 HTTP 状态码解耦，生产响应永不泄漏内部信息。

## 里程碑

M0 设计冻结（文档 01–06 + ADR）→ M1 垂直切片（route → controller → bind/validate → QueryBuilder → response/error）→ … → v1.0。完整路线图见文档 01 §4。
