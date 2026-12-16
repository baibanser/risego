# 覆盖率基线（文档 05 §1 门禁 #1，Q6 分项棘轮）

- 口径：`go test -coverpkg=./... -coverprofile=coverage.txt ./...`（跨包覆盖）
- 日期：2026-12-16（v1.7.1 发布准备实测）

## 双轨门禁

1. **全仓 total 棘轮**（既有）：`MIN_COVERAGE=61 bash scripts/coverage-check.sh`，
   v1.1.2 53% → v1.3.1 58% → v1.3.2 起 61% → v1.5.0 实测 66.7% → v1.6.0 70.7% →
   v1.6.1 70.9% → v1.7.0 71.8% → **v1.7.1 实测 71.7%**。
2. **逐包分项棘轮**（Q6 新增）：`docs/coverage-baseline.txt` 锁定各包实测值
   （留 0.5pp 余量），低于基线即 CI 失败；反向校验新包必须登记基线。
   - **语义是防回归棘轮，不是目标值**——核心包 ≥80%、数据层 ≥85%（docs/05 §1）
     为逐步逼近目标，只允许上调基线、禁止下调（有意下调须 CHANGELOG 说明）。
   - `-coverpkg=./...` 的重复块按位置去重取 max count 后语句加权聚合。

## 逐包现状（v1.7.1 实测，2026-12-16）

| 包 | 覆盖率 | 基线 | 目标 | 状态 |
| --- | --- | --- | --- | --- |
| paginate | 100.0% | 99.5 | — | 达标 |
| event | 97.6% | 66.2 | — | 达标 |
| plugin | 97.4% | 95.7 | 核心 ≥80% | 达标 |
| lang | 95.7% | 95.2 | — | 达标 |
| errs | 90.6% | 80.7 | 核心 ≥80% | 达标 |
| schedule | 90.2% | 87.7 | — | 达标 |
| session | 89.4% | 85.6 | 核心 ≥80% | 达标 |
| validate | 87.7% | 87.2 | 核心 ≥80% | 达标 |
| middleware | 86.9% | 86.1 | 核心 ≥80% | 达标 |
| crypt | 84.2% | 83.7 | 核心 ≥80% | 达标 |
| schema | 82.1% | 80.1 | 核心 ≥80% | 达标 |
| view（v1.6.0 新增） | 81.9% | 81.4 | 核心 ≥80% | 达标 |
| risego（根包） | 81.4% | 70.2 | 核心 ≥80% | 达标 |
| storage | 80.2% | 73.6 | — | 达标 |
| auth | 79.0% | 76.5 | 核心 ≥80% | 补测后上调 |
| cache | 79.9% | 74.8 | 核心 ≥80% | 补测后上调 |
| orm | 77.2% | 73.0 | 数据层 ≥85% | 补测后上调 |
| metrics | 77.5% | 76.0 | — | 达标 |
| cli | 74.1% | 60.7 | — | 达标 |
| config | 73.3% | 70.6 | 核心 ≥80% | 补测后上调 |
| database | 68.0% | 64.0 | 数据层 ≥85% | 补测后上调 |
| mail | 67.5% | 52.2 | — | 达标 |
| migrate | 56.3% | 55.4 | 数据层 ≥85% | 补测后上调 |
| queue | 50.8% | 46.5 | 数据层 ≥85% | 补测后上调 |

`cmd/rise`、`internal/*`、`examples/*` 为工具/示例，不设基线与目标。

## integration 口径（数据层真实环境，v1.4.0 E 后续挂棘轮）

PG/MySQL 运行时路径（连接池、advisory lock、`queue/postgres.go`、
`database/mysql` 全部 0% 函数）只能由 integration job 的真实库测试覆盖；
本地无 DSN 时集成测试 skip，integration 口径与 quality 口径数值一致、不可复现。

**已挂棘轮（v1.4.0 E 后续）**：integration job 的数据层覆盖率步骤升级为
分项棘轮门槛（`docs/coverage-baseline-int.txt`，初值 70.1% 来自首个 CI
运行，留 0.5pp 余量）。基线文件登记 database/orm/migrate 三包；
quality 同款脚本 `coverage-check.sh` 通过 `COV_FILE`/`BASELINE`/`MIN_COVERAGE`
环境变量参数化复用。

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
queue/cache/session 并上调基线，但数据层 ≥85% 目标仍需继续补测（需 CI 注入 MySQL/Redis 服务复测）。

## 结论

顶层公开包全部纳入分项棘轮，新包（audit/openapi）已登记基线；当前核心包大多 ≥80%
（cli 79.9% 接近），数据层 quality/integration 口径仍未达 85% 目标（integration 实测约 75–87%）。
继续按「补测 → 上调基线」路径推进，禁止下调；integration 门禁已纳入
queue/cache/session，需在 CI 注入 PG/MySQL/Redis services 后复测确认。
