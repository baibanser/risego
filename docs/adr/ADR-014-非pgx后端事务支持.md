# ADR-014：非 pgx 后端事务支持

- 状态：已采纳
- 日期：2026-12-12（v1.3.2）
- 影响文档：04、database、sqlite、mysql、migrate

## 背景

`Transaction` 硬依赖 pgx 池 `BeginTx`（tx.go）——SQLite/MySQL 适配器 pool==nil
直接 panic；tx.go 12 个函数 0% 覆盖（集成测试本地跳过）；migrate 因依赖事务
同样无法在 SQLite 上运行。ADR-010 的 QueryExecer 边界需要事务能力扩展。

## 关键决策

1. **`SQLTx` 导出接口**：Query/Exec/Commit/Rollback（返回 pgx.Rows/CommandTag，
   与 QueryExecer 形态一致）——适配器的 `*sql.Tx` 包装实现（rows/CommandTag
   复用既有包装）。
2. **`TxStarter` 可选接口**：`BeginSQL(ctx, isoLevel string) (SQLTx, error)`——
   适配器实现；MySQL 映射 `sql.Level*`，SQLite 忽略隔离级别。
3. **Tx 结构抽象**：增 `stx SQLTx` 字段；Commit/Rollback 分支（stx 优先，
   pgx.Tx 兜底）——pgx 路径零改动。
4. **隔离级别**：`Isolation(level)` 既有 API 不变（pgx.TxOptions 承载）；适配器
   路径读 `to.IsoLevel` 字符串映射。
5. **SAVEPOINT 嵌套**：现有 SQL 形态（SAVEPOINT/ROLLBACK TO/RELEASE）跨方言
   通用，零改动；内层复用父事务 q。
6. **migrate SQLite 分支**：ensureTable 补 SQLite DDL（INTEGER AUTOINCREMENT +
   datetime('now') 默认值——runOne 仅插 name/batch）。

## 范围边界

- 适配器事务无 `pgx.TxOptions.AccessMode/Deferrable`（只映射隔离级别）。
- pgx 路径行为零改动（回归保障）；SQLite 适配器事务无自动重试（40001 重试
  为 pgx 语义）。
