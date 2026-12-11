# ADR-010：SQLite 驱动边界（仅 ORM/测试场景）

- 状态：已采纳
- 日期：2026-12-12（v1.1.0）
- 影响文档：04、database/sqlite、schema、orm

## 背景

总纲 §1.4 将 SQLite 列为 v1.1（仅测试场景）。集成测试此前依赖 testcontainers/PG
（本地无 Docker 自动跳过），导致多个真实缺陷（First/Value LIMIT 0、
唯一冲突映射）在本机开发期未暴露。SQLite 可消除此盲区。

## 选项

1. **modernc.org/sqlite（纯 Go）** + pgx.Rows 适配器 → `database.DB`。
2. mattn/go-sqlite3（CGO）。CI 构建/交叉编译受限。
3. 仅用 Docker。当前方案已跳过——本缺陷案例证明盲区代价过高。

## 结论

选 1：`database/sqlite` 子包，`sqlite.Open(path) (*database.DB, error)`。
经 `database.NewFromQueryExecer(q, opts...)` 构造（querier 接口导出为 QueryExecer）。
pgx.Rows 适配器包装 `*sql.Rows`。

**边界**（写入 ADR，不做承诺）：
- queue / migrate / advisory lock 仍 **PG-only**（SKIP LOCKED / advisory lock 为 PG 特有能力）。
- schema 方言：BIGSERIAL→INTEGER PRIMARY KEY AUTOINCREMENT、TIMESTAMPTZ→TEXT、
  JSONB→TEXT、NUMERIC(p,s)→NUMERIC；仅覆盖测试场景的核心列类型。
- **仅用于测试与本地开发**，生产使用 PG（D07）。

## 影响

- `database` 包导出 `QueryExecer` 接口与 `NewFromQueryExecer` 构造。
- `schema.Builder` 增 `WithDialect(DialectSQLite)`。
- 新增子包依赖 `modernc.org/sqlite`（footprint 由 ADR 记录，仅构建 sqlite 子包时引入）。
- `orm/sqlite_test.go` 全生命周期跑在 SQLite 上（`go test ./...` 即跑，无需 Docker）。
