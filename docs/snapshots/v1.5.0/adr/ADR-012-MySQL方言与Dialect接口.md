# ADR-012：MySQL 方言与 Dialect 接口

- 状态：已采纳
- 日期：2026-12-12（v1.2.0）
- 影响文档：04、database、schema、orm、migrate

## 背景

D07 确立「PG 首发直写，方言接口留 stub，MySQL v1.2」。v1.0–v1.1 代码中无任何
Dialect 抽象：`toSQL` 硬编码 `$n` 改写、标识符 `"` 包裹、schema 类型 PG 字面量、
migrate pg_advisory_lock、orm Create 走 INSERT...RETURNING。

## 关键约束

- MySQL **无 RETURNING**；池化连接下 `SELECT LAST_INSERT_ID()` 不可靠（跨连接）。
- MySQL 标识符用 backtick；占位符原生 `?`。
- `CREATE INDEX` 不支持 IF NOT EXISTS（迁移只跑一次，渲染 plain 可接受）。
- queue 依赖 SKIP LOCKED 语义——**queue 仍 PG/Redis-only**（MySQL 部署用 Redis 队列驱动）。

## 结论

1. **`database.Dialect` 枚举**：`DialectPostgres`（默认）/`DialectMySQL`/`DialectSQLite`。
2. **`Dialecter` 可选接口** `Dialect() Dialect`：adapters 实现；QueryBuilder/orm/migrate
   从 exec 断言获取，缺省 PG——PG 路径零改动（回归保障）。
3. **`IDInsertExecer` 可选接口** `ExecReturningID(ctx, sql, args...) (string, error)`：
   mysql/sqlite 适配器经 `database/sql` `Result.LastInsertId()` 实现（同连接内由 driver
   返回，无跨连接问题）。
4. **Create 策略**：
   - PG：INSERT...RETURNING（现状，int64/uuidPK 双分支不变）；
   - MySQL/SQLite int64：ExecReturningID 回填；
   - **uuidPK + MySQL/SQLite：客户端 crypto/rand 生成 UUID v4** 随 INSERT 写入
     （MySQL 无 RETURNING，表达式默认值取回困难——客户端生成最简可靠）。
5. **schema**：colDef 增抽象类型 kind 枚举；`Builder.WithDialect` 按方言映射表渲染
   （PG = 现状字面量；MySQL：BIGSERIAL→BIGINT AUTO_INCREMENT PRIMARY KEY、UUID→CHAR(36)、
   BOOLEAN→TINYINT(1)、NUMERIC→DECIMAL、JSONB→JSON、TIMESTAMPTZ→DATETIME(6)、
   now()→CURRENT_TIMESTAMP(6)、索引去 IF NOT EXISTS）。
6. **migrate**：withLock 按方言换语句（MySQL = GET_LOCK/RELEASE_LOCK，返回 0 → 报锁占用；
   连接亲和已由 Acquire 保证）；版本表 DDL 复用 schema 映射。
7. **标识符**：PG/SQLite 双引号；MySQL backtick；`database.QuoteIdent(name, dialect)` 导出。

## 范围边界（不做承诺）

- queue 不支持 MySQL 后端（v1.2）；SQLite 保持「仅测试」边界（ADR-010）。
- MySQL 版本基线：8.0+（SKIP LOCKED 若未来支持 queue、表达式默认值等依赖 8.0）。
- 测试：MySQL 集成用 testcontainers（CI）；本地无 Docker 自动跳过——
  PG（本地真实）+ SQLite（本地无 Docker）承担回归主责。
