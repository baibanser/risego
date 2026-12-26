# RiseGo 架构边界与包层级

> 权威机器清单：[`docs/package-layers.json`](package-layers.json)（ADR-063）；默认 API 入口见 [`docs/04-数据库与ORM设计规范.md` §0.1](04-数据库与ORM设计规范.md)。本页只说明原则与使用方式，不复制完整逐包清单。

## 1. 三层定义

| 层 | 定义 | 典型能力 | 约束 |
| --- | --- | --- | --- |
| **core（核心层）** | 框架核心层：全部 Starter 模板（含 `minimal` 与 `api/web/admin`）允许直接 import 的公开包集合及其传递依赖。`minimal` 只装配其中 `config`/`database`/`middleware` 等最小子集，`api/web/admin` 额外装配 `session`/`cache`/`queue`/`schedule`/`metrics`/`view` 等 core 包 | 根包、`errs`、`config`、`database`、`orm`、`validate`、`paginate`、`schema`、`migrate`、`cli`、`cache`、`session`、`queue`、`schedule`、`metrics`、`middleware`、`auth`、`tenant`、`lang`、`view` 及默认驱动 | 只依赖 core；模板只能 import core（包级 import 闭包 ≠ 默认装配清单；是否默认装配见 §2 模板表与符号例外表） |
| **optional（可选设施层）** | 通用但需显式 import/配置才生效的设施、驱动与扩展 | `crypt`、`event`、`mail`、`storage`、`database/decimal`、`cache/{memory,redis,database}`、`session/database`、`queue/driver/redisbackend`、`schedule/pgrecorder`、`view/i18n`、`storage/s3`（独立 module） | 可依赖 core/optional；不得依赖 professional；不进入默认模板 |
| **professional（专业层）** | 企业治理、安全协议、业务契约扩展类能力 | `audit`、`auth/{mfa,oidc,rbac}`、`idempotency`、`openapi`、`plugin` | 显式 opt-in，默认关闭/不装配；新增须 ADR 与符号例外登记；`plugin` 标 `experimental` 但 v2.x 内同样受 SemVer 门禁冻结（`experimental` 仅表示下一 major 可调整） |

混合包（根包 `risego`、`middleware`、`database`、`orm`、`auth`、`metrics`）中的非核心能力（模板系统、租户隔离、N+1 诊断、RBAC 策略、策略授权等）以 `symbol_exceptions` 登记“有效层 + 默认状态 + 理由”，不改变包级归类；`tenant` 底层包因被根包/ORM 静态依赖归 core，其隔离功能属于 professional/默认关闭。查询范围默认严格为 V2.0 库/ORM 默认行为（ADR-086）；兼容逃生口 `WithoutRequireQueryLimit`（已标 `Deprecated` 并归入 `non_default` deprecated 类别，ADR-096）作为 optional/off 符号例外登记。

## 2. Starter 模板分层与默认模板边界

| 模板 | 定位 | 默认装配（ADR-067） |
| --- | --- | --- |
| `minimal`（默认） | 基础层入门 | 仅 core：`config/database.yaml` + 最小 `.env.example`（`RISEGO_DATABASE_DSN` 启用数据库，`RISEGO_APP_ADDR` 可选）/数据库（严格读取范围）/基础中间件/healthz + 模块边界测试；不生成 auth/cache/log/queue/session/app 配置，不含 OTEL/Metrics/Session/Redis/TokenAuth/CSRF/限流/View |
| `api` | 进阶层（生产设施） | api 模板：OTEL/Trace、Metrics、Session/Redis、TokenAuth、CSRF、RateLimit 等 |
| `web` / `admin` | 进阶层（页面） | api + `view` 页面/静态资源；admin 额外 `/admin` 页面 |

三层入门说明见 [`docs/quickstart.md`](quickstart.md)。`internal/templates/{starter,starter-minimal,starter-web,starter-admin,crud,module,simple,command,middleware}` 的 `.go.tmpl` 均只允许 import core 包（`command` 模板仅额外使用 `github.com/spf13/cobra` CLI 框架）（`internal/archcheck/layers_test.go` 校验；模板与 `examples/multi-module` 均生成/内置 `bootstrap/module_boundary_test.go` 校验跨模块与模块内依赖方向）。

### 2.1 各层导入、初始化、配置与资源关闭约定（RG20-010/011，ADR-087）

| 层 | 导入 | 初始化 | 配置 | 资源关闭 |
| --- | --- | --- | --- | --- |
| **core** | 默认模板/生成器只 import core；`tenant` 作为 core 低层包存在，但租户隔离能力默认 off | 在 `bootstrap` 显式构造（`database.New`、`middleware.*`、`risego.New` 等）；无全局容器、无 `init()` 自动注册；`minimal` 不初始化租户/专业身份/Redis/Session/OTEL | 仅用 `config.Load[T]`（`config/<name>.yaml` + `RISEGO_*` env 覆盖；未知字段/非法值 fail-fast）；启动最早阶段 `config.LoadDotenv(".env")`（OS 环境变量优先，`RISEGO_NO_DOTENV=1` 可关闭）；`minimal` 只生成并读取 `config/database.yaml`，`.env` 仅需 `RISEGO_DATABASE_DSN`（启用 DB/`/readyz`/迁移；不配则以无数据库模式启动），`RISEGO_APP_ADDR` 可选（默认 `:8080`） | `App` 不拥有 DB/Redis/队列等资源：bootstrap 注册 `StageClose` 关闭 DB/池/Redis，OTel 注册 `StageFlush`；进程内组件用取消+等待且组件超时严格小于 App 阶段/Hook/总预算；未注入 App 的资源由装配方关闭 |
| **optional** | 仅显式 import（驱动/设施包，不进入核心模板闭包） | 应用按需显式构造（`api/web/admin` 模板或业务 bootstrap），例如 Redis Session/缓存、队列驱动、Storage、Mail、Event、i18n | 对应能力显式传入配置/环境变量（如 `REDIS_ADDR`、`METRICS_TOKEN`、`OTEL_EXPORTER_OTLP_ENDPOINT`）；不配置时该能力不启用，不隐式降级为危险默认值 | 由 bootstrap 在 `StageClose`/`StageFlush` 显式关闭，或由组件自身 `Run`/`WithShutdownTimeout`/调用方关闭；关闭顺序遵循 docs/02 §4–§5 |
| **professional** | 仅显式 opt-in；禁止进入默认模板、生成器或 Starter 闭包 | 应用显式装配（如租户仓储 `WithTenantColumn`、`middleware.TenantFromClaim`/`RequireTenant`、RBAC/MFA/OIDC/Idempotency/OpenAPI/Plugin）；默认关闭，不要求普通 CRUD 理解或初始化 | 由应用在 bootstrap/模块中显式加载；租户启用后缺失/非法租户 fail-closed（`unauthorized`），不得因分层治理放宽或关闭隔离 | 由应用装配方显式负责关闭/释放；框架不自动接管其生命周期 |

自动化守卫：`internal/archcheck` 的 `TestTemplatesImportCoreOnly`（全部 `.go.tmpl` 直接 import 仅 core）、`TestStarterTemplateClosureHasNoOptionalOrProfessional`（按模板叠层合并后计算传递闭包零 optional/professional；`minimal` 直接依赖不含 `tenant`/`auth/{mfa,oidc,rbac}`/`audit`/`idempotency`/`openapi`/`plugin`）、`TestCorePackagesDoNotImportOptionalOrProfessional`（core 不依赖 optional/professional）与 `internal/scaffold/template_files_test.go`（minimal 配置唯一/minimal `.env.example`/默认配置加载、四模板 `config.Load` 与生成配置一致）。

## 3. 依赖方向与模板边界

- `core` 包不得 import `optional`/`professional`（`internal/*`、`view/internal/*` 实现包除外）。
- `optional` 包不得 import `professional`；`professional` 仅依赖 core 及自身。
- `internal/templates/**/*.go.tmpl`（含 `starter-{minimal,web,admin}` 叠加层与 `crud/module/simple/command/middleware`）只允许 import core 包；模板需要新能力时必须先在 ADR 中重评层级。
- 框架包不得 import `app/...` 或 `examples/...`（`internal/archcheck` 既有守卫）。

上述规则由 `internal/archcheck` 机器校验：层级清单与公开包完全一致且无重复、api-surface 包均在分层中（`surface_exempt` 自 ADR-095 起清零，不再允许例外）、全部模板 core-only 且 Starter 模板传递闭包零 optional/professional（`closure_test.go`）、依赖方向合法、`symbol_exceptions` 符号真实存在且不得过期。

## 3. 新增公开包 / 符号 / Option 准入清单（R1/R5）

1. **归层**：在 `docs/package-layers.json` 为新增公开包选择唯一层；混合包中的特殊能力写入 `symbol_exceptions`。
2. **ADR**：新增公开包/导出符号/Option/Config 必须附 ADR（`docs/adr/ADR-*.md`），说明背景、默认行为、opt-in 路径、对普通 CRUD 的影响。
3. **默认关闭**：未设置新 Option/Config 时行为与旧版本一致；新能力显式开启；不得进入 starter/CRUD 默认模板（除非另立 ADR 并重评层级）。
4. **默认路径唯一**：新增入口若与既有默认路径竞争，必须先在 `docs/04` §0.1 说明默认选择，其他入口标为高级/迁移路径。
5. **同步文档**：更新相关 docs/README/AGENTS/llms/Skills/示例，并通过 `doctest`、`docs_consistency`、`skillcheck`。
6. **兼容性**：v2.x 不删除/改名导出符号（`plugin` 同样受 `apicheck`/SemVer 门禁冻结，仅有 `status: "experimental"` 标记）；新增符号重新生成 `api-surface.json` 并在 CHANGELOG 记录。

## 3.1 `api-surface.json` 事实源字段契约

机器事实源为带版本号的顶层对象（`schema_version: 2`；仅含 `_test.go` 的测试专用目录不收录），`packages` 数组每项对应一个公开包：

| 顶层字段 | 说明 |
| --- | --- |
| `schema_version` | 结构版本，当前为 `2`（`skillcheck`/`archcheck` 与 `apisurface -diff` 同时兼容历史裸数组基线） |
| `module` | 生成时的模块导入路径（根模块 `github.com/baibanser/risego/v2`；`storage/s3` 独立 module 为其自身路径） |
| `generated_by` | 固定为 `internal/apisurface` |
| `packages` | 公开包条目数组（字段见下表） |

`packages` 条目字段：

| 字段 | 说明 |
| --- | --- |
| `package` | 完整导入路径键（如 `github.com/baibanser/risego/v2/orm`）；旧版短键仅在 `apisurface -diff` 对照历史基线时兼容归一 |
| `name` | Go 包名，供 `skillcheck` 等消费者解析 |
| `layer` | `core` / `optional` / `professional`，读自 `docs/package-layers.json` |
| `status` | 仅非 stable 包输出（`plugin` 为 `experimental`）；稳定包省略——未输出 `status` 即视为 `stable`，AI 消费方不得把缺省当作未知 |
| `deprecated` | 带 `Deprecated:` GoDoc 的导出符号（顶层符号用裸名，方法/接口方法用 `Type.Method`） |
| `non_default` | 非默认推荐路径符号 → 类别（`advanced` / `migration` / `restricted` / `deprecated`）。两源合并：`docs/package-layers.json` 的 `symbol_exceptions`（分层/默认关闭）与 `docs/migration/README.md` §2 表格（弃用/受限/兼容规则）；按包作用域解析，方法键保留完整 `*Type.Method` / `Type.Method`，不按裸符号名全局匹配 |
| `non_default_layers` | 与 `non_default` 并列的符号级有效层映射（如 `RequirePermissionWithPolicy → professional`、`WithNPlusOneThreshold → optional`），保留 `symbol_exceptions` 中的 `layer` 信息，避免类别压平分层信息 |
| `types` / `funcs` / `vars` / `consts` / `methods` | 导出符号名；`methods` 同时收录导出接口方法（`Type.Method`）与具名类型方法（`*Type.Method`） |
| `signatures` | 规范化类型/函数/方法签名（`type:` / `func:` / `method:` 前缀） |

`apisurface -diff <root> <current.json> <base.json>` 在需要校验 BREAKING 时读取 `API_SURFACE_BASE_DIR` 作为基线目录（仅本地/受控 diff 路径；CI 强制门禁为 `internal/apicheck`）。新增/修改字段须同步本表、`ADR-095` 与 `internal/archcheck` 校验。

## 4. 当前已知边界与后续事项

- `queue/driver/redisbackend` 为公开可 import 包，自 ADR-095 起 `api-surface` 升级为 `go/packages` 全深度类型扫描（自动跳过嵌套 module 与 `internal`），已完整收录于 `api-surface.json` 与 `optional` 层，`surface_exempt` 清零。
- `storage/s3` 为独立 Go module，通过 `storage/s3/api-surface.json` 单独校验。
- `cli` 静态依赖 `migrate`/`queue`/`schedule`、`metrics` 依赖 `schedule`，因此这些包按“默认依赖闭包”规则归 core；若未来拆依赖迁移出 optional，需新增 ADR。
- **已知静态耦合取舍（评审复核记录）**：`metrics` 对 `schedule` 的静态引用属于历史包级依赖，为保持 v2.x SemVer 兼容不在 v2 内强行拆包搬迁公开类型；`plugin` 层标 `status: "experimental"`，但 v2.x 内同样受 SemVer/`apicheck` 冻结——`experimental` 仅表示其接口设计仍可能在下一 major 调整，不提供 v2 内破坏性变更通道。下一步解耦仅在未来 major 立项评审。
- 不把本表当完整包清单；以 `docs/package-layers.json` 为准。
