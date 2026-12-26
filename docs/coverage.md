# 覆盖率基线（文档 05 §1 门禁 #1，Q6 分项棘轮）

- 口径：`go test -coverpkg=./... -coverprofile=coverage.txt ./...`（跨包覆盖）
- 日期：2026-12-20（v1.8.2 示例配置发布；覆盖率继续沿用 v1.8.0 实测同值）

## 双轨门禁

1. **全仓 total 棘轮**（既有）：`MIN_COVERAGE=61 bash scripts/coverage-check.sh`，
   v1.1.2 53% → v1.3.1 58% → v1.3.2 起 61% → v1.5.0 实测 66.7% → v1.6.0 70.7% →
   v1.6.1 70.9% → v1.7.0 71.8% → **v1.7.1 实测 71.7%**。
2. **逐包分项棘轮**（Q6 新增）：`docs/coverage-baseline.txt` 锁定各包实测值
   （留 0.5pp 余量），低于基线即 CI 失败；反向校验新包必须登记基线。
   - **语义是防回归棘轮，不是目标值**——核心包 ≥80%、数据层 ≥85%（docs/05 §1）
     为逐步逼近目标，只允许上调基线、禁止下调（有意下调须 CHANGELOG 说明）。
   - `-coverpkg=./...` 的重复块按位置去重取 max count 后语句加权聚合。
   - ADR-102：除顶层包聚合外，脚本同时按模块相对子包聚合；基线可按需登记公开/专业子包条目（当前 `auth/oidc`、`auth/rbac`、`auth/mfa` 已单列），避免子包回归被同目录高覆盖包平均掩盖。

## 逐包现状（v1.7.15 未发布增量实测，2026-12-18）

口径：`go test -coverpkg=./... -coverprofile=coverage.txt ./...`（跨包覆盖；本地 PostgreSQL `root/root` 与 Redis 参与）后 `bash scripts/coverage-check.sh`，total **82.7%**（阈值 61%），26 个基线包全部通过（脚本按模块路径首段聚合：`mail` 含 `mail/smtp`，`schedule` 含 `schedule/pgrecorder`）。

| 包 | 实测覆盖率 | 基线 | 目标 | 状态 |
| --- | --- | --- | --- | --- |
| paginate | 100.00% | 99.5 | — | 达标 |
| errs | 100.00% | 93.2 | 核心 ≥80% | 达标 |
| plugin | 98.57% | 96.8 | 核心 ≥80% | 达标 |
| event | 97.62% | 97.1 | — | 达标 |
| schema | 95.83% | 81.6 | 核心 ≥80% | 达标 |
| lang | 95.65% | 95.1 | — | 达标 |
| schedule | 95.59% | 92.9 | — | 达标 |
| storage | 94.31% | 85.3 | — | 达标 |
| crypt | 93.98% | 93.4 | 核心 ≥80% | 达标 |
| mail | 92.61% | 86.8 | — | 达标 |
| validate | 91.04% | 90.5 | 核心 ≥80% | 达标 |
| orm | 89.89% | 89.0 | 数据层 ≥85% | 达标 |
| middleware | 89.80% | 89.3 | 核心 ≥80% | 达标 |
| audit | 89.52% | 88.2 | — | 达标 |
| openapi | 89.49% | 87.8 | — | 达标 |
| database | 88.48% | 87.5 | 数据层 ≥85% | 达标 |
| queue | 87.20% | 86.0 | 数据层 ≥85% | 达标 |
| session | 87.13% | 86.8 | 核心 ≥80% | 达标 |
| migrate | 85.90% | 85.0 | 数据层 ≥85% | 达标 |
| cache | 84.56% | 84.3 | 核心 ≥80% | 达标 |
| risego（根包） | 84.55% | 83.4 | 核心 ≥80% | 达标 |
| metrics | 84.11% | 83.0 | — | 达标 |
| config | 83.93% | 83.4 | 核心 ≥80% | 达标 |
| auth | 83.01% | 81.4 | 核心 ≥80% | 达标 |
| view | 81.96% | 81.4 | 核心 ≥80% | 达标 |
| cli | 81.48% | 79.3 | — | 达标 |

`cmd/rise`、`internal/*`、`examples/*` 为工具/示例，不设基线与目标。

## integration 口径（数据层真实环境，v1.4.0 E 后续挂棘轮）

PostgreSQL 运行时路径（连接池、advisory lock、`queue/postgres.go` 等）由真实库测试覆盖
（ADR-035 起移除 MySQL/SQLite 适配器；单元测试默认使用本地隔离 schema 的 PostgreSQL，
`-short` 模式跳过依赖数据库的用例）；integration job 仍注入 PG/Redis services 复测。

**已挂棘轮（v1.4.0 E 后续）**：integration job 的数据层覆盖率步骤升级为
分项棘轮门槛（`docs/coverage-baseline-int.txt`，初值 70.1% 来自首个 CI
运行，留 0.5pp 余量）。基线文件登记 cache/database/migrate/orm/queue/session 六包；
quality 同款脚本 `coverage-check.sh` 通过 `COV_FILE`/`BASELINE`/`MIN_COVERAGE`
环境变量参数化复用。2026-12-18 实测（`-tags integration`，本地 PG/Redis）total **88.8%** ≥75%：
cache 84.56 ≥84.1、database 89.71 ≥75.9、migrate 86.56 ≥80.4、orm 89.97 ≥80.1、
queue 90.24 ≥84.6、session 87.13 ≥86.3，通过。

v1.6.0（2026-12-15）新增 `view` 包：登记初始基线 81.4（留 0.5pp 余量），发布准备
实测 81.9%；全仓 total 实测 70.7%（阈值 61%，较 v1.5.0 66.7% 提升，源于
event/生命周期/View 等新增回归测试）。quality 基线维持现状（无回归，棘轮只
上调）；integration 基线由 CI 真库 job 复测（本机无 DSN 未重跑）。

v1.6.1（2026-12-16）可靠性修复：新增队列 Fencing/Redis Lua 原子化、Cache.Remember
隔离、Storage `os.Root`、JWT NumericDate、View 深冻结等实现与回归测试；全仓 total
实测 70.9%（阈值 61%），所有包均高于分项基线。queue/auth 因新增错误分支与 Lua 包装
Go 代码，实测值相对 v1.6.0 记录略有下降但仍高于基线；quality 基线维持现状（无回归）。

v1.7.0（2026-12-16）架构加固：新增 Auth Policy、Database Rows/Result 适配、
ShutdownConfig/OnCommit 有界池、Session CAS 三驱动实现、Plugin/Config 扩展、
Queue Lease Renewal、Schedule/SMTP 测试；全仓 total 实测 71.8%（阈值 61%），24 个
顶层包全部高于分项基线；quality 基线维持现状（无回归，棘轮只上调）。

v1.7.1（2026-12-16）查询接口去 pgx 与剩余审计项闭环：公开 Rows/Result 契约迁移、
真实 Redis 集成测试与 CI 服务、OnCommit 自动排空、Plugin 弱引用清理、config:check
输出明确化；全仓 total 实测 71.7%（阈值 61%），所有包均高于分项基线（database 因
pgx 适配代码删除后统计口径变化略降）；quality 基线维持现状。

v1.7.7（2026-12-16）企业级加固、P2/P3 与阶段 2 能力：新增逐层错误映射、CSRF/嵌套事务/事务错误分类、
Ping/Close、Redis 锁 TTL、内存缓存并发、PG 空队列 Lag、starter 配置/CRUD/`/metrics` 鉴权、`Context.ServeHTTP`、
P2/P3 数据层与体验修复、`audit`/`auth/oidc`/`auth/mfa`/`openapi`、traceparent/队列 CLI/Lag 等测试。
quality 口径全仓 total 实测 **74.7%**（阈值 61%）；分项基线全部上调并通过（新增 `audit`/`openapi` 登记；
auth/storage/config 等升至 80%+），仅 `cli`（79.9%）、数据层 `database`/`migrate`/`queue`/`orm`
quality 口径仍低于 80/85 目标。integration 口径（PG 实测）total **79.3%**：database 75.46%、
migrate 77.00%、orm 81.10%、queue 80.18%、cache 82.21%、session 87.34%；已扩展 integration 门禁覆盖
queue/cache/session 并上调基线，但数据层 ≥85% 目标仍需继续补测（需 CI 注入 PostgreSQL/Redis 服务复测）。

v1.7.9（2026-12-16）评审整改（ADR-034）：补充校验消息、readyz/停机 hook 稳定性、内存锁、Argon2 边界、Redis trace、数据库池默认值/超时选项、迁移 checksum/预构建/锁超时、OIDC 加固、API 语义签名、队列 PG 后端与文档一致性测试。
quality 口径全仓 total 实测 **78.4%**（阈值 61%，较首轮 75.6% 与 v1.7.7 的 74.7% 提升）；分项全部高于既有基线，本轮按“补测 → 上调”提升 validate、crypt、cache、auth、database、migrate、queue、audit、openapi、risego 基线（未下调任何基线）；继续整改批补充 OIDC/upload Fuzz 后 auth/database 覆盖小幅提升，基线相应上调。
integration 口径本机 PG/Redis 实测 total **81.1%**：cache 85.11%、database 76.91%、migrate 81.43%、orm 81.19%、queue 85.61%、session 87.34%，六项基线同步上调并留 ≥1pp 余量（database 基线上调至 75.9%）。数据层 quality 口径仍低于 85% 目标（database 73.0%、migrate 69.3%、queue 77.0%、orm 80.5%），继续补测推进。

v1.7.11（2026-12-17）企业级审查整改（ADR-036）：新增数据库超时/取消错误映射、Remember panic 隔离、队列 drain（WithShutdownTimeout）、指标 method 归一、异步审计排空/panic 隔离、OIDC 状态清理、Starter 安全默认与边界校验回归测试；补齐示例烟雾测试（`examples/plugin-hello` 插件路由、`examples/blog-api` 迁移金丝雀）。
quality 口径本机（真实 PostgreSQL/Redis）实测 total **82.7%**（阈值 61%）：database **88.49%**、migrate **85.90%**、orm **89.91%**、queue **86.67%**、cache 85.54%、auth 83.01%、audit 89.52%、metrics 84.11%、risego 84.24%、storage 94.34%、errs 93.94%（其余包均高于既有基线）；**数据层四包均达到 ≥85% 目标**，本轮分项基线按实测上调（database 87.5、migrate 85.0、orm 89.0、queue 86.0，未下调任何基线）。integration 口径本轮 `-tags integration` 与 `-race` 全量通过（真实 PG + Redis 本地环境）。

v1.7.12（2026-12-17）框架侧 P0 治理（ADR-037）：新增 PostgreSQL 18 兼容回归（嵌套事务 40001 整体回滚、Doctor 最低版本校验）、ORM After Hook 语义测试、blog-api Outbox 原子性测试与 `examples/idempotency` 测试；本地 PG18 integration 口径（`-coverpkg=./database/...,./orm/...,./migrate/...,./queue/...,./cache/...,./session/...`）实测 total **88.8%**：cache 85.54%、database 89.61%、migrate 86.56%、orm 89.91%、queue 89.59%、session 87.56%，均高于 `docs/coverage-baseline-int.txt` 现有基线；无导出 API 变更。

v1.7.13（2026-12-17）替代发布（ADR-037）：补齐 `schedule` 确定性覆盖率用例（默认 slogRecorder skipped/error、EveryMinute/Add 校验、每日任务 due 分支、锁获取错误），修复 CI quality 覆盖率门禁 `schedule 91.45% < 92.9%`；本地实测 `schedule 100.0%`、质量口径全仓 total **82.9%**（阈值 61%），28 包全部 ≥ 现有基线。

v1.8.2（2026-12-20）示例配置文档发布：blog-api 配置全量注释与 bootstrap Config 字段完善；新增 bootstrap 配置加载测试，覆盖率口径无下降（沿用 83.9% 实测，28 项基线不调整）。

v1.8.1（2026-12-20）替代发布：同 v1.8.0 治理内容 + DAST 脚本显式使用 `--template api`；本地实测 total **83.9%** 不变，基线无回归。

v1.8.0（2026-12-20）v1.8 治理发布（ADR-062–072）：三层边界/默认路径/多模块/CRUD PATCH-UUID/迁移接线与集成测试/AI 任务首轮记录/生命周期联动；本地 `go test -coverpkg=./... -coverprofile=... ./...` 实测全仓 total **83.9%**（阈值 61%），28 个现有基线包全部 ≥ 基线（orm 90.03%、database 89.59%、migrate 85.53%、queue 87.67%、risego 86.03%、tenant 100.00%、crypt 98.84% 等）；分项基线维持不变（无回归，棘轮只升不降）；integration 口径由 CI PG16/18 + Redis 复测。

v1.7.24（2026-12-19）多模块与 ORM 开发体验专项整改（ADR-058–061）：新增多模块路由/生成器骨架与 `examples/multi-module`、CRUD PUT/PATCH 三态与 `:nullable`、ORM 严格范围模式/租户关联隔离/文档示例 doctest 测试。本地 `release-check --full` quality 口径 `go test -coverpkg=./... -coverprofile=... ./...` 实测全仓 total **84.6%**（阈值 61%），28 个现有基线包全部 ≥ 基线（orm 89.62%、database 89.46%、migrate 85.53%、queue 87.40%、risego 85.97%、tenant 100.00%、idempotency 89.57% 等）；分项基线维持不变（棘轮只升不降，本轮无回归）；integration 口径由 CI integration job 真实 PG/Redis 复测。

## 结论

顶层公开包全部纳入分项棘轮，并新增 professional 子包（`auth/oidc`、`auth/rbac`、`auth/mfa`）单列棘轮（ADR-102，`docs/coverage-baseline.txt` 共 31 条基线，含 v1.7.18 新增顶层 `idempotency` 与 `tenant` 包）；2026-12-18 质量口径
total **82.7%**（阈值 61%），各登记包全部 ≥ 基线，数据层 quality 口径
（database 88.48%、migrate 85.90%、orm 89.89%、queue 87.20%）均已达到 ≥85% 目标；
integration 口径 total **88.8%**（六包基线 cache/database/migrate/orm/queue/session 均通过）。
继续按「补测 → 上调基线」推进，禁止下调。


> ADR-035（PostgreSQL 单库收口）移除了 MySQL/SQLite 适配器与方言分支，代码与测试口径已变化；
> 分项基线与覆盖率数值以 CI 实测为准，变更后应同步更新基线并保持只升不降的原则。
