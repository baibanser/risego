# ADR-035：PostgreSQL 单库收口与 MySQL/SQLite 兼容移除

- 状态：已采纳（v1.7.10，BREAKING；后续对外主版本发布需升级 `/v2` module path）
- 日期：2026-12-17（v1.7.10）
- 影响文档：README、01、02、04、05、db-dialects、queue-contract、release-checklist、security-checklist、coverage、llms.txt、api-surface、CHANGELOG、.agents/skills
- 取代/终止：ADR-010（SQLite 驱动边界）、ADR-012（MySQL 方言与 Dialect 接口）、ADR-014（非 pgx 后端事务支持）、ADR-019（方言体系集中化）中关于多方言支持的部分

## 背景

框架主要服务公司内部项目，数据库统一为 PostgreSQL。多方言支持带来了持续的维护成本与
依赖面：`database/mysql`、`database/sqlite` 适配器与 `github.com/go-sql-driver/mysql`、
`modernc.org/sqlite`（纯 Go SQLite，模块体积大且带入多条间接依赖）；CI 需要额外
维护 MySQL 8 service 与集成测试；schema/migrate/orm/rbac/cache/session/queue 中散布
`Dialect` 分支与 MySQL 特有约定（`GET_LOCK`、DDL 隐式提交恢复流程等）。

## 决策

1. **删除 `database/mysql` 与 `database/sqlite` 适配器包**，移除 `go.mod` 中
   `github.com/go-sql-driver/mysql` 与 `modernc.org/sqlite` 依赖。
2. **移除多方言抽象与公开符号**：
   - `database.Dialect`（`DialectPostgres/DialectMySQL/DialectSQLite`）、`Dialecter`；
   - `database.IDInsertExecer`、`ObservedIDInsertExecer`、`SingleConnLocker`、`SQLTx`、`TxStarter`；
   - `database.QueryExecer`、`NewFromQueryExecer`、`DB.Dialect/ExecReturningID/Lock`、
     `Tx.Dialect/ExecReturningID/ExecReturningIDObserved`、`DB.ExecReturningIDObserved`；
   - `database.QuoteIdent` 收敛为单参数 `QuoteIdent(name string)`；
     `QueryBuilder.WithDialect`、`schema.Builder.WithDialect` 移除；
   - `database.CommandTagFromSQL`/`NormalizeDriverValue` 等非 pgx 兼容辅助函数移除。
3. **收敛各层实现为 PostgreSQL 单一代码路径**：
   - `database`：`$n` 占位符、双引号标识符、`RETURNING` 主键、`ON CONFLICT` Upsert、JSONB 函数；
     移除 `?` 占位符、MySQL `ON DUPLICATE KEY`、非 pgx `q` 路由与 `database/sql` 适配路径。
   - `schema`：仅渲染 PostgreSQL 原生类型与 `now()`/`gen_random_uuid()`，移除类型/默认值/索引方言映射。
   - `migrate`：仅 PostgreSQL advisory lock、DDL 事务回滚与版本表；移除 `GET_LOCK`、SQLite PRAGMA
     checksum 检查及 MySQL 失败恢复约定。
   - `orm`：仅 `INSERT ... RETURNING` 路径；读取 PostgreSQL `uuid` 列时把 pgx 返回的 `[16]byte`/`[16]uint8`
     映射为 UUID 字符串（修复此前仅 SQLite TEXT 测试掩盖的 PG UUID 映射缺陷）。
   - `auth/rbac`、`cache/database`、`session/database`、`queue`、`plugin`：移除方言分支、非 PG 守卫与
     适配器相关接口（同时修复 `session/database.SaveVersion` 中 PostgreSQL 不接受未使用参数 `$3` 的缺陷）。
4. **测试改为直连 PostgreSQL**：SQLite 内存库单测全部改为使用隔离 schema 的本地 PostgreSQL；
   `-short` 模式下跳过依赖 PostgreSQL 的测试；CI quality job 增加 PostgreSQL service。
   MySQL 集成测试、SQLite/方言渲染断言删除。
5. **API 兼容**：本次移除导出符号属于有意 BREAKING（ADR-015 门禁要求 major≥2 才可放行，1.x module path 下将被拦截；迁移说明见 CHANGELOG v1.7.10）；后续对外主版本发布需完成 `/v2` module path 升级。

## 影响

- 依赖面：移除 MySQL/SQLite 驱动及 `modernc.org/*` 间接依赖，缩小供应链与模块体积。
- 运维/CI：移除 MySQL service 与对应集成任务；本地与 CI 测试需要可用 PostgreSQL
  （`RISEGO_TEST_PG_DSN`，本地默认 `postgres://root:root@localhost:5432/postgres?sslmode=disable`）。
- 文档：`docs/db-dialects.md` 改写为 PostgreSQL 单库契约表；01/02/04/05、README、
  queue-contract、release/security checklist、coverage、llms.txt 与技能说明同步更新。
- 迁移：外部使用 MySQL/SQLite 适配器的代码需自行维护驱动或切回 PostgreSQL。
