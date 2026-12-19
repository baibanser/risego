# ADR-067：入门模板分层与 onboarding（minimal 默认）

- 状态：已采纳（v1.8.0）
- 日期：2026-12-19
- 影响文档：README、docs/quickstart.md、docs/index.md、docs/en/quick-start.md、docs/en/routing.md、docs/architecture-boundaries.md、docs/02、mkdocs.yml、AGENTS、llms、cmd/rise、internal/scaffold、internal/templates、internal/archcheck、cmd/rise/docs_consistency_test.go

## 背景

审查报告与第 3 批目标要求：普通 CRUD 入门只呈现核心层 API，OTEL/Session/Redis/TokenAuth/CSRF/限流/Metrics 等生产设施移到进阶层。此前 `rise new` 默认 `api` 模板首屏即包含全部生产设施，开发者与 AI 容易把生产基础设施当作日常 CRUD 前置知识；同时 `docs/03` 缺少“基础层/进阶层/专业层”的使用分层入口。

## 决策

1. 新增 `minimal` Starter 模板并设为 `rise new` 默认（空模板回退 minimal）：
   - 通过 `internal/templates/starter-minimal/` overlay 覆盖基础 starter 的 `bootstrap/app.go` 与 `README.md`，复用其余共享文件（`main.go`、`go.mod`、`.env.example`、7 个 `config/*.yaml`、`routes/{api,auth,web}.go`、占位目录、`bootstrap/module_boundary_test.go`）。
   - minimal bootstrap 只装配：`config.Load[DatabaseConfig]("database")`、地址环境变量兼容、`database.New(pool, database.WithRequireQueryLimit())`（严格读取范围，ADR-064）、DB `StageClose` hook、基础中间件（RequestID/AccessLog/Recover/SecurityHeaders/BodyLimit/CORS）、`routes.Register` 与 `/api/v1/healthz`；不导入/不装配 OTEL、Trace、Metrics、Session、Redis、TokenAuth、CSRF、RateLimit、View。
   - CRUD 路由仍需显式传入认证包装；minimal 下 `routes.RequireAuth` 默认拒绝未认证（401），README 明确切换到 `--template api|web|admin` 获得登录/令牌认证与生产设施。
2. `api`、`web`、`admin` 模板行为保持不变，作为进阶层/生产模板。
3. 新增 `docs/quickstart.md` 作为三层入门唯一入口（基础层 minimal / 进阶层 api|web|admin / 专业层 opt-in 能力），README、docs/index、docs/en、mkdocs 导航与架构边界文档引用同一入口。
4. 守卫：`internal/archcheck/layers_test.go` 模板 core-only 扫描加入 `starter-minimal`；docs_consistency 检查 quickstart/模板默认文案；测试覆盖 minimal 正负断言、显式 api 模板测试与 e2e 健康检查。

## 兼容性与影响

- `rise new` 默认生成物变化：新项目默认不包含 Session/CSRF/TokenAuth/限流/Metrics/OTEL；需要生产设施请显式 `--template api`（或 web/admin）。这是 CLI 脚手架行为变化，不涉及框架公开 API，`api-surface.json` 无变化。
- 已有项目不受影响；`api/web/admin` 模板与生成测试保持原行为。

## 测试覆盖

`internal/scaffold/scaffold_test.go`（API 模板显式测试 + minimal 正负断言 + boundary 文件）、`cmd/rise/main_test.go`（默认 flag/生成）、`cmd/rise/doctor_config_test.go`（minimal 七件套配置）、`e2e_rise_test.go`（默认 minimal 编译/route:list/serve healthz、api 模板 metrics 测试显式 `--template api`）、`docs_consistency_test.go`、`internal/archcheck/layers_test.go`。
