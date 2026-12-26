# 数据库契约表（PostgreSQL 单库）

> 依据：ADR-016/017/019、ADR-034、ADR-035（PostgreSQL 单库收口）。
> 自 ADR-035 起框架**仅支持 PostgreSQL**（pgx/v5）：MySQL 与 SQLite 适配器、
> `database.Dialect`/`Dialecter` 与 `database/sql` 非 pgx 后端路径均已移除，
> 不再保留多方言支持矩阵。

## 查询构造（QueryBuilder）

| 功能 | 契约 |
| --- | --- |
| 条件/排序/分页/Join | 构建期直接输出 `$n` 占位符（v1.4.0 B1；v1.7.2 取消执行期改写） |
| 标识符引号 | 双引号（`database.QuoteIdent` 白名单校验，支持 `schema.table`/`alias.column` 限定名） |
| WhereRaw | 无占位符的纯静态片段允许空 args（不推荐业务动态值）；含 `?` 时必须绑定且数量一致；引号/注释/dollar-quoted 内 `?` 视为字面量（v1.7.2/ADR-099 统一口径） |
| JSON 路径（WhereJSONPath） | path 段参数化；数值类型/数字形态字符串按 guarded numeric（`jsonb_typeof = 'number'` + `CASE`）比较，bool 按 guarded boolean，其他字符串比较 `#>>` 文本；`WhereJSONTextPath` 始终文本（ADR-099） |
| JSON Contains / KeyExists | `@>` / `jsonb_exists(col, $n)`（v1.7.2 起） |
| Upsert | `ON CONFLICT (conflictCols) [WHERE 冲突谓词] DO UPDATE/NOTHING`；部分唯一索引需 `UpsertWithOptions(..., WithConflictWhere(...))`（谓词支持 `?` 绑定）；未提供谓词时仅在非事务执行器（`*DB`）下于唯一匹配部分唯一索引存在时自动推断重试一次；事务内（`*Tx`）42P10 不查询目录直接映射 conflict/409 并提示显式谓词（ADR-100/101） |
| Increment/Decrement | `col = col + $n` / `col = col - $n` |
| InsertAll | 单语句最多 65535 参数，按列数动态分块（单块 ≤500 行） |

## 主键与 ID 回填

| 功能 | 契约 |
| --- | --- |
| 自增主键 | `BIGSERIAL PRIMARY KEY` / `SERIAL PRIMARY KEY`（`INSERT ... RETURNING` 回填） |
| uuidPK | DB 端 `gen_random_uuid()` + `RETURNING` 回填（ORM 读取 `uuid` 列时映射为字符串） |
| 复合主键 | `PrimaryKey(cols...)` 表级约束（v1.4.0 C1c） |

## 事务

| 功能 | 契约 |
| --- | --- |
| 事务入口 | `pgx pool.BeginTx`（`database.Transaction`/`Tx.Transaction`） |
| 隔离级别 | `database.Isolation(level)`（默认 ReadCommitted） |
| 嵌套 | SAVEPOINT（三层+ Warn；内层回滚/panic 语义见文档 04 §7） |
| 序列化冲突重试 | `WithRetry`（40001/40P01） |
| 事务内队列投递 | `queue.DispatchTx`（任务与业务写同事务原子提交，ADR-018） |

## DDL（schema.Builder）

| 功能 | 契约 |
| --- | --- |
| 类型映射 | PostgreSQL 原生类型（`BIGSERIAL`/`UUID`/`JSONB`/`TIMESTAMPTZ`/`NUMERIC` 等） |
| DEFAULT 函数 | `TimestampTZNow`/`TimestampsTZ`/`SoftDeletesTZ` 输出裸 `now()`；`Column.Default` 普通字符串按字面量单引号包裹并转义内部单引号（支持连字符/ISO 日期等，需用 `Raw` 或专用构造器输出函数调用，不要依赖 `Default` 输出 `now()`/`gen_random_uuid()`） |
| 标识符引号 | 双引号（`database.QuoteIdent`） |
| CREATE INDEX | `CREATE INDEX IF NOT EXISTS "idx_<table>_<col>" ...`；默认名超过 63 字节截断并加 8 位哈希后缀，列级 `Column.Index()` 复用同一规则（ADR-099） |
| 复合主键 | `PRIMARY KEY (c1, c2)`（v1.4.0 C1c） |

## 周边设施

| 功能 | 契约 |
| --- | --- |
| migrate 互斥 | `pg_try_advisory_lock` + 100ms 退避（可取消；`WithLockTimeout` 支持等待超时） |
| migrate 版本表 | `schema.Builder` 渲染（v1.7.9 增 `checksum` 列/校验；旧表自动补列并扩为 `VARCHAR(128)` 容纳 v2 双向哈希） |
| migrate DDL 原子性 | PostgreSQL DDL 可事务回滚；`Migrate` 先构建校验全部迁移；`Rollback/Fresh` 先完整预检全部目标批次再执行首条 Down（ADR-099） |
| RBAC 四表 | `schema.Builder` 渲染（ADR-013） |
| 队列 | PostgreSQL 驱动（`SKIP LOCKED`、租约所有权、`DispatchTx`、失败归档/重投） |
| cache（database 驱动） | `ON CONFLICT` + `convert_from/convert_to` 原子 `Incr` |
| session（database 驱动） | `ON CONFLICT`、CAS 版本更新、`Purge` 批清理 |
| 文本列返回值 | `string`（pgx 原生） |

### 迁移失败恢复约定

PostgreSQL DDL 可事务回滚；单个迁移失败时该迁移所在事务整体回滚，不会留下半成品对象。
仍应遵守：停写核对 `migrate:status` 与 schema；已应用迁移 checksum 不一致返回 `conflict`，
禁止修改已应用迁移内容或手动篡改 checksum 绕过；恢复完成后重跑 `migrate:status` 与业务冒烟，
并保留变更 SQL/记录。
