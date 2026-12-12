# 覆盖率基线（文档 05 §1 门禁 #1，Q6 分项棘轮）

- 口径：`go test -coverpkg=./... -coverprofile=coverage.txt ./...`（跨包覆盖）
- 日期：2026-12-12（v1.3.4 第三批，Q6）

## 双轨门禁

1. **全仓 total 棘轮**（既有）：`MIN_COVERAGE=61 bash scripts/coverage-check.sh`，
   v1.1.2 53% → v1.3.1 58% → v1.3.2 起 61% → **v1.3.4 实测 64.4%**。
2. **逐包分项棘轮**（Q6 新增）：`docs/coverage-baseline.txt` 锁定各包实测值
   （留 0.5pp 余量），低于基线即 CI 失败；反向校验新包必须登记基线。
   - **语义是防回归棘轮，不是目标值**——核心包 ≥80%、数据层 ≥85%（docs/05 §1）
     为逐步逼近目标，只允许上调基线、禁止下调（有意下调须 CHANGELOG 说明）。
   - `-coverpkg=./...` 的重复块按位置去重取 max count 后语句加权聚合。

## 逐包现状（v1.3.4 实测，2026-12-12）

| 包 | 覆盖率 | 基线 | 目标 | 状态 |
| --- | --- | --- | --- | --- |
| paginate | 100.0% | 99.5 | — | 达标 |
| plugin | 96.2% | 95.7 | 核心 ≥80% | v1.5.0 新增包，达标 |
| lang | 95.7% | 95.2 | — | 达标 |
| schedule | 88.2% | 87.7 | — | 达标 |
| validate | 87.7% | 87.2 | 核心 ≥80% | 达标 |
| middleware | 86.6% | 86.1 | 核心 ≥80% | 达标 |
| session | 86.1% | 85.6 | 核心 ≥80% | 达标 |
| crypt | 84.2% | 83.7 | 核心 ≥80% | 达标 |
| schema | 81.5% | 81.0 | 核心 ≥80% | 达标 |
| errs | 81.2% | 80.7 | 核心 ≥80% | 达标 |
| auth | 77.0% | 76.5 | 核心 ≥80% | 补测后上调 |
| metrics | 76.5% | 76.0 | — | 达标 |
| cache | 75.3% | 74.8 | 核心 ≥80% | 补测后上调 |
| storage | 74.1% | 73.6 | — | 达标 |
| orm | 73.5% | 73.0 | 数据层 ≥85% | 补测后上调 |
| config | 71.1% | 70.6 | 核心 ≥80% | 补测后上调 |
| risego（根包） | 70.7% | 70.2 | 核心 ≥80% | 补测后上调 |
| event | 66.7% | 66.2 | — | 达标 |
| database | 64.5% | 64.0 | 数据层 ≥85% | 补测后上调（大量 0% 函数为 PG/MySQL 运行时路径，靠 integration 口径） |
| cli | 61.2% | 60.7 | — | 补测后上调 |
| migrate | 55.9% | 55.4 | 数据层 ≥85% | 补测后上调 |
| mail | 52.7% | 52.2 | — | 补测后上调 |
| queue | 50.4% | 49.9 | 数据层 ≥85% | 补测后上调 |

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

## 结论

22 个顶层包全部纳入分项棘轮；6 个核心包（auth/cache/orm/database/queue/migrate）
低于目标值，按「先报告、后固化阈值」路径逐版本补测上调（总纲 §13.5 #1）。
