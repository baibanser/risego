# RiseGo 架构边界与包层级

> 权威机器清单：[`docs/package-layers.json`](package-layers.json)（ADR-063）；默认 API 入口见 [`docs/04-数据库与ORM设计规范.md` §0.1](04-数据库与ORM设计规范.md)。本页只说明原则与使用方式，不复制完整逐包清单。

## 1. 三层定义

| 层 | 定义 | 典型能力 | 约束 |
| --- | --- | --- | --- |
| **core（核心层）** | Starter 与 `make:crud` 默认模板的直接 import 及其传递依赖闭包 | 根包、`errs`、`config`、`database`、`orm`、`validate`、`paginate`、`schema`、`migrate`、`cli`、`cache`、`session`、`queue`、`schedule`、`metrics`、`middleware`、`auth`、`tenant`、`lang`、`view` 及默认驱动 | 只依赖 core；模板只能 import core；包内专业能力默认关闭（见符号例外表） |
| **optional（可选设施层）** | 通用但需显式 import/配置才生效的设施、驱动与扩展 | `crypt`、`event`、`mail`、`storage`、`database/decimal`、`cache/{memory,redis,database}`、`session/database`、`queue/driver/redisbackend`、`schedule/pgrecorder`、`view/i18n`、`storage/s3`（独立 module） | 可依赖 core/optional；不得依赖 professional；不进入默认模板 |
| **professional（专业层）** | 企业治理、安全协议、业务契约扩展类能力 | `audit`、`auth/{mfa,oidc,rbac}`、`idempotency`、`openapi`、`plugin` | 显式 opt-in，默认关闭/不装配；新增须 ADR 与符号例外登记 |

混合包（根包 `risego`、`middleware`、`database`、`orm`、`auth`、`metrics`）中的非核心能力（模板系统、租户隔离、严格范围模式、N+1 诊断、RBAC 策略、策略授权等）以 `symbol_exceptions` 登记“有效层 + 默认状态 + 理由”，不改变包级归类；`tenant` 底层包因被根包/ORM 静态依赖归 core，其隔离功能属于 professional/默认关闭。

## 2. Starter 模板分层与默认模板边界

| 模板 | 定位 | 默认装配（ADR-067） |
| --- | --- | --- |
| `minimal`（默认） | 基础层入门 | 仅 core：配置/数据库（严格读取范围）/基础中间件/healthz + 模块边界测试；不含 OTEL/Metrics/Session/Redis/TokenAuth/CSRF/限流/View |
| `api` | 进阶层（生产设施） | api 模板：OTEL/Trace、Metrics、Session/Redis、TokenAuth、CSRF、RateLimit 等 |
| `web` / `admin` | 进阶层（页面） | api + `view` 页面/静态资源；admin 额外 `/admin` 页面 |

三层入门说明见 [`docs/quickstart.md`](quickstart.md)。`internal/templates/{starter,starter-minimal,crud}` 均只允许 import core 包（`internal/archcheck/layers_test.go` 校验；模板与 `examples/multi-module` 均生成/内置 `bootstrap/module_boundary_test.go` 校验跨模块与模块内依赖方向）。

## 3. 依赖方向与模板边界

- `core` 包不得 import `optional`/`professional`（`internal/*`、`view/internal/*` 实现包除外）。
- `optional` 包不得 import `professional`；`professional` 仅依赖 core 及自身。
- `internal/templates/starter/*.go.tmpl` 与 `internal/templates/crud/*.go.tmpl` 只允许 import core 包；模板需要新能力时必须先在 ADR 中重评层级。
- 框架包不得 import `app/...` 或 `examples/...`（`internal/archcheck` 既有守卫）。

上述规则由 `internal/archcheck/layers_test.go` 机器校验：层级清单与 `go list` 公开包完全一致且无重复、api-surface 包均在分层中或 `surface_exempt`、模板 core-only、依赖方向合法、`symbol_exceptions` 符号真实存在且不得过期。

## 3. 新增公开包 / 符号 / Option 准入清单（R1/R5）

1. **归层**：在 `docs/package-layers.json` 为新增公开包选择唯一层；混合包中的特殊能力写入 `symbol_exceptions`。
2. **ADR**：新增公开包/导出符号/Option/Config 必须附 ADR（`docs/adr/ADR-*.md`），说明背景、默认行为、opt-in 路径、对普通 CRUD 的影响。
3. **默认关闭**：未设置新 Option/Config 时行为与旧版本一致；新能力显式开启；不得进入 starter/CRUD 默认模板（除非另立 ADR 并重评层级）。
4. **默认路径唯一**：新增入口若与既有默认路径竞争，必须先在 `docs/04` §0.1 说明默认选择，其他入口标为高级/迁移路径。
5. **同步文档**：更新相关 docs/README/AGENTS/llms/Skills/示例，并通过 `doctest`、`docs_consistency`、`skillcheck`。
6. **兼容性**：1.x 不删除/改名导出符号；新增符号重新生成 `api-surface.json` 并在 CHANGELOG 记录。

## 4. 当前已知边界与后续事项

- `queue/driver/redisbackend` 为公开可 import 包，但 `api-surface` 目前仅扫描深度 2；已记入 `surface_exempt` 并以编译/集成测试保证，后续单独评估扫描深度扩展。
- `storage/s3` 为独立 Go module，通过 `storage/s3/api-surface.json` 单独校验。
- `cli` 静态依赖 `migrate`/`queue`/`schedule`、`metrics` 依赖 `schedule`，因此这些包按“默认依赖闭包”规则归 core；若未来拆依赖迁移出 optional，需新增 ADR。
- 不把本表当完整包清单；以 `docs/package-layers.json` 为准。
