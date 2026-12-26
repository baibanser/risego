# ADR-099：数据层专项审查治理——迁移双向校验、查询契约与缓存锁隔离

- 状态：已采纳（Accepted；`review-2026-12-25-db-orm.md` 整改）
- 日期：2026-12-25
- 实现状态：已实现（`migrate`、`cli`、`database`、`orm`、`schema`、`cache`、`internal/cachekey` 及对应回归测试已落地）
- 影响文档：`docs/04-数据库与ORM设计规范.md`、`docs/db-dialects.md`、`docs/manual/15-cli.md`、`docs/manual/14-misc.md`、`README.md`、`.agents/skills/`、`internal/templates/appskills/`、`api-surface.json`、`CHANGELOG.md`
- 关联 ADR：ADR-004、ADR-005、ADR-017、ADR-025、ADR-030、ADR-037、ADR-043、ADR-045、ADR-048、ADR-050、ADR-055、ADR-077、ADR-083、ADR-086、ADR-094、ADR-096

## 背景

真实 PostgreSQL / Redis 复现确认数据访问层存在一组组合语义与安全门禁缺陷：

- 迁移 `Fresh` 在回滚后才因 `_destructive` 门禁失败且丢失调用方选项；checksum 只覆盖 `Up`，篡改 `Down` 可绕过校验删除无关表；`Rollback/Fresh` 在循环中逐项校验导致半回滚。
- ORM 软删除位于用户条件列表，`WhereOr`/`WhereOrGroup` 可绕过；写操作静默忽略 `Limit/Page/OrderBy` 等读语义修饰造成超范围更新/删除；JSON 路径按文本比较导致数值错误或字典序；分组 `Count` 生成 `SELECT * ... GROUP BY`，聚合函数静默丢弃分组/分页/去重；Schema 列修饰依赖字符串替换，`Nullable().Unique()` 丢约束且延迟句柄改错列。
- Redis/database 缓存锁与普通缓存共享 `lock:` 命名空间，普通 `Set/Delete` 可破坏活动锁；观测执行路径外泄原始 pgx 错误，查询 span/耗时在行迭代前结束；OnCommit worker 在 `DB.Close` 后泄漏。
- P2/P3：创建/更新不一致的时间戳覆盖与过期模型值、列名误放行点号、`ScopeWhere` 写操作误报空条件、分页偏移溢出、负数游标、preloader 静默覆盖、`Scan` 超深嵌入静默截断、DSN 连接池参数被覆盖、集成测试共享 `public` 固定表等。

## 决策

1. **迁移 API 纯增量**：保留 `Fresh`/`Rollback` 签名，新增 `FreshWithOptions`/`RollbackWithOptions` 与 `AllowLegacyChecksum()`；`migrate`、`migrate:fresh` 补 `--allow-destructive`，`migrate:rollback`/`migrate:fresh` 增加 `--allow-legacy-checksum`。
2. **checksum v2 覆盖 Up+Down**：checksum 采用域分离 + 语句长度前缀的 `v2:<sha256>` 并写入扩宽到 `VARCHAR(128)` 的 `rise_migrations.checksum`。`Migrate` 校验 v2 双分支、验证旧 Up-only 后升级旧记录（Down 无法构建时保留旧值并告警）；`Rollback/Fresh` 默认拒绝旧格式（需先执行一次 `migrate` 升级），显式 `AllowLegacyChecksum()` 才按旧算法校验 Up。旧记录在首次升级前已篡改的 Down 无法追溯，是明确的升级边界。
3. **先规划后执行**：`Rollback`/`Fresh` 读取全部目标批次后一次性校验存在性、不可逆、checksum、Up/Down 构建与破坏性门禁，通过后才执行首条业务 DDL。`Fresh` 对已应用过的 `_destructive` 视为此前已批准，仅待应用/新引入的破坏性迁移需要显式允许；运行期数据库错误仍可能产生部分回滚。
4. **软删除进入受保护 scope 层**：ORM 默认软删除改用 `ScopeWhere(deleted, nil)`；`DropNullCond` 优先移除 `scopes` 中的匹配 `IS NULL` 项，仅 `Unscoped`/`OnlyTrashed` 调用，租户等其它 scope 不受影响。
5. **写操作 fail-closed**：`Update/Delete/Increment/Decrement/Upsert` 遇到会被忽略的 `Limit/Page/NoLimit/OrderBy/Join/GroupBy/Having/Distinct/Field/行锁` 返回 `invalid_argument`；`requireWhere` 计入 `scopes`。
6. **JSONPath 类型化**：`WhereJSONPath`/`OrJSONPath` 对数值与数字形态字符串使用 `jsonb_typeof = 'number'` + `CASE` 的 numeric 比较，bool 使用 guarded boolean，其他字符串按文本比较；新增 `WhereJSONTextPath`/`OrJSONTextPath`（含 ORM 透传）提供显式文本语义。分组 `Count` 固定投影为分组键；单值聚合拒绝分组/分页/排序/去重/窗口等会被忽略的修饰。
7. **缓存锁独立命名空间**：`internal/cachekey` 定义保留前缀 `__risego:` 与锁物理前缀 `__risego:lock:`；三驱动的数据方法运行时拒绝保留前缀 key，锁方法拒绝已带前缀的逻辑 key；`cache/database` 锁迁入独立 `rise_cache_locks` 表。旧 `lock:*` 普通缓存 key 不再是锁命名空间，继续合法。
8. **观测与错误边界**：所有 DB/Tx/QueryBuilder/CompoundQuery 查询与执行入口返回 `wrapDB` 标准化的 `*errs.Error`；`observedRows` 在 EOF/`Err`/`Close` 幂等收尾 span、耗时指标与慢日志（`Scan`/`Values` 错误也计入观测），并在耗尽时关闭底层 Rows 释放超时取消。
9. **Schema 结构化列**：`Table.cols` 改为结构化列定义，`Column` 持有自身索引，修饰顺序无关；列名参数必须为单段标识符；列级索引复用 `Index` 的 63 字节哈希命名；`Default` 字符串单引号转义、数值/布尔裸输出；列类型参数与 `AddColumn` 片段在构造期校验。
10. **一致性收口**：`Create` 仅补零值时间戳，所有更新路径单次操作共享一个 `now` 并回写模型后再执行 `AfterUpdate`；拆分表名/列名标识符校验；OnCommit 执行器支持关闭与排空；`Page` 溢出与非法游标拒绝；重复 preloader、`Scan` 超深嵌入报错；DSN 显式连接池参数在 Options 零值时生效；集成测试改用 `testpg` 隔离 schema 并关闭连接池。

## 兼容性与升级

- 新增符号为纯增量：`FreshWithOptions`、`RollbackWithOptions`、`AllowLegacyChecksum`、`WhereJSONPath` 同族文本 API、`OrJSONTextPath`；`Fresh`/`Rollback` 旧签名不变。
- 行为收紧（需阅读升级说明）：写操作携带读语义修饰从“忽略”改为 `invalid_argument`；`Rollback/Fresh` 对旧 checksum 默认失败；JSONPath 数字形态字符串改为数值比较（需要字典序用 `WhereJSONTextPath`）；缓存 key 若使用 `__risego:` 前缀将被拒绝；查询观测耗时纳入行迭代阶段。
- 锁命名空间切换存在滚动发布窗口：旧版本写入的 `lock:*` 锁对新版本不可见，`cache/database` 旧 `rise_cache` 中的锁不迁移到 `rise_cache_locks`，升级前应排空或避免跨版本持锁。
- `cache/database` 升级交付：锁方法不会自动建表，升级后首次使用锁前必须调用一次 `Store.Ensure(ctx)`，或在迁移中创建同构表（`Ensure` 同时创建 `rise_cache` 与 `rise_cache_locks`）：
  ```sql
  CREATE TABLE IF NOT EXISTS "rise_cache_locks" (
    key VARCHAR(512) PRIMARY KEY,
    value BYTEA NOT NULL,
    expires_at TIMESTAMPTZ
  )
  ```
  使用 `schema.Builder` 时可用 `b.Raw` 写入上述等价 DDL（key 为主键、value 为 BYTEA NOT NULL、expires_at 可空 TIMESTAMPTZ）。物理键带 14 字节前缀 `__risego:lock:`，数据库锁逻辑 key 长度不得超过 498 字节。

## 验证

- 回归测试：`migrate/review_regression_test.go`、`database/review_write_guard_test.go`、`database/review_query_semantics_test.go`、`database/review_error_observe_test.go`、`database/review_p3_test.go`、`orm/review_soft_delete_test.go`、`orm/review_timestamp_ident_test.go`、`orm/review_p3_test.go`、`schema/review_schema_test.go`、`schema/review_unique_integration_test.go`、`cache/{redis,memory,database}/lock_namespace_test.go`。
- 外部复审复现集（见仓库外层复审目录，不纳入本仓库路径校验）目标 18/18 通过；真实 PG/Redis 集成命令见计划与 `docs/04` §9。
