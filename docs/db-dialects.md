# 数据库方言契约表（三库 × 功能矩阵）

> 本文是 RiseGo 三库（PostgreSQL / MySQL / SQLite）功能契约的集中对照表。
> 依据：ADR-012（MySQL 方言与 Dialect 接口）、ADR-010（SQLite 边界）、
> ADR-008（队列）、ADR-014（事务）、ADR-017/019。标注三类：
> **一致**（集中实现 + 测试）、**差异**（文档化差异，实现按方言分派）、
> **PG-only**（仅 PostgreSQL 支持，其余方言守卫报错）。
>
> 支持级别：PostgreSQL = 第一优先级（生产主力）；MySQL = 生产支持；
> SQLite = 开发/测试/轻量部署（ADR-010）。

## 查询构造（QueryBuilder）

| 功能 | PostgreSQL | MySQL | SQLite | 状态 |
| --- | --- | --- | --- | --- |
| 条件/排序/分页/Join | 构建期直接输出 `$n` 占位符 | 构建期直接输出 `?` 占位符 | 构建期直接输出 `?` 占位符 | 一致（v1.4.0 B1 透传；ADR-027 取消执行期改写） |
| WhereRaw | 强制绑定参数（S01）；引号/注释/dollar-quoted 内 `?` 视为字面量；占位符数量须与参数一致（v1.7.2） | 同 | 同 | 一致 |
| JSON 路径（WhereJSONPath） | `col #>> $n`（path 参数化） | `col->>'path'` 字面量（path 白名单校验） | 同 MySQL | 差异（SEC-001；完整 JSON 方言函数留待后续） |
| JSON Contains / KeyExists | `@>` / `jsonb_exists(col, $n)`（v1.7.2 起） | 守卫报错 | 守卫报错 | PG-only（v1.4.0 C2 守卫） |
| Upsert | `ON CONFLICT ... DO UPDATE/NOTHING` | `ON DUPLICATE KEY UPDATE` | 同 PG 语法 | 差异（ADR-012） |
| Increment/Decrement | `col + $n` | `col + ?` | 同 | 一致 |

## 主键与 ID 回填

| 功能 | PostgreSQL | MySQL | SQLite | 状态 |
| --- | --- | --- | --- | --- |
| 自增主键 | `BIGSERIAL PRIMARY KEY`（RETURNING 回填） | `BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY`（LastInsertId 回填，v1.3.3 属性顺序修复） | `INTEGER PRIMARY KEY AUTOINCREMENT` | 差异（ADR-012 §3；schema.Builder 集中渲染） |
| uuidPK | DB 端 `gen_random_uuid()` + RETURNING 回填 | 客户端 crypto/rand v4 | 客户端 v4 | 差异（ADR-011/012） |
| 复合主键 | `PrimaryKey(cols...)` 表级约束（v1.4.0 C1c） | 同 | 同 | 一致 |

## 事务

| 功能 | PostgreSQL | MySQL | SQLite | 状态 |
| --- | --- | --- | --- | --- |
| 事务入口 | `pgx pool.BeginTx` | `TxStarter.BeginSQL`（隔离级别映射 sql.Level*） | `BeginSQL`（忽略隔离级别） | 差异（ADR-014） |
| 嵌套 | SAVEPOINT（三层+ Warn） | 同 | 同 | 一致（v1.3.3 CORE-005） |
| 序列化冲突重试 | `WithRetry`（40001） | 同 | 同 | 一致 |
| 事务内队列投递 | `DispatchTx`（PG-only 守卫） | 守卫报错 | 守卫报错 | PG-only（ADR-018） |

## DDL（schema.Builder，v1.4.0 C1a-C1c 集中渲染）

| 功能 | PostgreSQL | MySQL | SQLite | 状态 |
| --- | --- | --- | --- | --- |
| 类型映射 | 原样 | BIGSERIAL→AUTO_INCREMENT 系、UUID→CHAR(36)、BOOLEAN→TINYINT(1)、JSONB→JSON、TIMESTAMPTZ→DATETIME(6)、NUMERIC→DECIMAL | 自增→INTEGER PK AUTOINCREMENT、UUID→TEXT、JSONB→TEXT、TIMESTAMPTZ→TEXT | 一致（schema.mapType 集中；SQLite 未映射 BOOLEAN/NUMERIC——类型亲和兜底） |
| DEFAULT now() | `now()` | `CURRENT_TIMESTAMP(6)` | `(datetime('now'))` | 一致（mapDefault 集中） |
| 标识符引号 | 双引号 | backtick | 双引号 | 一致（database.QuoteIdent 集中，C1a） |
| CREATE INDEX | `IF NOT EXISTS` | 无 IF NOT EXISTS + backtick | `IF NOT EXISTS` | 差异（ADR-012） |
| 复合主键 | `PrimaryKey(cols...)` | 同 | 同 | 一致（v1.4.0 C1c） |
| MySQL 属性顺序 | — | NOT NULL 前置于 AUTO_INCREMENT | — | 差异（v1.3.3 修复，schema.add 集中） |

## 周边设施

| 功能 | PostgreSQL | MySQL | SQLite | 状态 |
| --- | --- | --- | --- | --- |
| migrate 互斥 | `pg_try_advisory_lock`（可取消） | `GET_LOCK` | no-op（单写者） | 差异（ADR-012 §6） |
| migrate 版本表 | schema.Builder 渲染（v1.4.0 C1b） | 同 | 同 | 一致 |
| RBAC 四表 | schema.Builder 渲染（v1.4.0 C1c） | 同（修复零测试盲区） | 同 | 一致 |
| 队列 | 全功能（SKIP LOCKED、DispatchTx） | 不支持 | 不支持 | PG-only（ADR-008/018） |
| cache（database 驱动） | `ON CONFLICT` + `::bigint` | 显式报错（v1.3.4 Q3） | `RETURNING` | 差异（MySQL 不支持，包文档声明） |
| session（database 驱动） | `ON CONFLICT` | 未支持 | UPSERT | 差异（包文档声明仅 PG/SQLite） |
| 文本列返回值 | string（pgx 原生） | string（NormalizeDriverValue 归一，CORE-003） | string（同左） | 一致（v1.3.3 CORE-003） |
