# PostgreSQL 高级能力边界与配方（ADR-051）

> 定位：RiseGo 核心 `database` 只承诺 `Table/Query/Exec` 与最小 `Rows/Result` 接口；以下高级能力不扩大核心 API，通过受控逃生口、明确边界与可复制配方使用。所有示例均为 SQL/运维配方，不改变 ORM 钩子、默认值标签、租户隔离或迁移事务契约。

## 1. COPY（批量导入/导出）

- 当前 `DB.Query/Exec` 不表达 PostgreSQL COPY 协议；`DB.Pool().CopyFrom(ctx, table, cols, rows)` 是受控逃生口（`COPY TO` 使用 `Pool.Acquire().Conn().PgConn().CopyTo`，SQL 不可参数化，不建议作为公共接口）。
- 约束：
  - COPY 占用一条连接直到整条语句结束；高并发/大批量必须限流或使用专用池，避免耗尽业务连接池。
  - 单行源错误或约束错误会中止整条 COPY；在 `DB.Transaction` 内使用可与业务写保持原子性，否则整批不保证部分提交语义。
  - COPY 绕过 ORM：不触发模型钩子、不应用 `default` 标签、不自动填充 `tenant_id`/时间戳/软删除列，也不做 `created_at`/`updated_at` 维护；列清单 MUST 显式包含隔离列并排除数据库生成列。
  - 长批量任务不要持有迁移 advisory lock。

```sql
-- 目标表列为显式列表；生成列（GENERATED ALWAYS AS ...）不得出现在 COPY 列清单
COPY "doc" ("tenant_id", "title", "body") FROM STDIN WITH (FORMAT csv, HEADER true)
```

- 回滚/取消：调用方 ctx 取消须释放 COPY 连接；失败后不要复用半完成的批量状态。

## 2. NOTIFY（事务内通知）

`pg_notify` 不需要新增 API：在事务内用参数化 `Exec` 发送，提交后送达，回滚则撤销：

```sql
SELECT pg_notify($1, $2);
```

- 通道名是标识符（≤63 字节）且 payload ≤8000 字节；业务 payload 建议仅放 ID，接收方回查数据库。
- NOTIFY 不持久化、断线丢通知，仅用于低延迟失效/唤醒提示；可靠异步副作用使用 `queue.DispatchTx`（Transactional Outbox）+ 幂等消费。

## 3. LISTEN（专用连接订阅）

LISTEN 是会话级状态，不能在连接池 `Query/Exec` 上长期使用：

- 必须使用专用连接/独立 pool（通常 `MaxConns=1`），不能占用共享业务池；
- 断线重连后必须重新 `LISTEN`，断线期间通知永久丢失；关闭前 `UNLISTEN *` 或直接关闭专用连接，避免 LISTEN 状态污染归还的连接；
- 回调/派发必须有界并定义慢消费者策略，避免通知堆积；
- LISTEN/NOTIFY 不是可靠队列。当前不提供 `DB.Listen` 公共 API；未来有真实消费方时按独立可选包设计（连接生命周期、重连、重订阅、背压）。

## 4. 全文检索（tsvector + GIN）

用 `schema.Builder.Raw` 创建显式 `regconfig` 生成列与 GIN 索引，查询使用 `QueryAs[T]`/`Query` 参数化 SQL：

```sql
-- 使用显式 regconfig：单参数 to_tsvector 依赖 default_text_search_config，不是 immutable，生成列会失败
ALTER TABLE "doc" ADD COLUMN "search_vector" tsvector
GENERATED ALWAYS AS (
  to_tsvector('simple'::regconfig, coalesce("title", '') || ' ' || coalesce("body", ''))
) STORED;

CREATE INDEX "idx_doc_search" ON "doc" USING GIN ("search_vector");
```

```sql
SELECT id, title, ts_rank_cd("search_vector", q) AS rank
FROM "doc", websearch_to_tsquery('simple'::regconfig, $1) q
WHERE "search_vector" @@ q AND "tenant_id" = $2
ORDER BY rank DESC
LIMIT $3
```

注意事项：

- `simple` 不做中文分词；中文全文检索需安装 `pg_jieba`/`zhparser` 等扩展并在部署前预检，索引/生成列表达式需与扩展配置一致。
- 大表新增生成列会重写表，GIN 索引放大写入成本；迁移事务包装（`migrate` 将每个迁移整体包事务）不支持 `CREATE INDEX CONCURRENTLY`，大表零停机建索引应在发布窗口前通过独立运维 runbook 执行。
- 原生 SQL/`QueryAs` 不会自动注入多租户条件（ADR-048）；必须显式带 `tenant_id` 过滤条件。

## 5. pgvector（可选扩展）

- 扩展安装通常需要超级用户或托管实例白名单：部署前预检 `pg_extension`/`pg_available_extensions`，不要假设普通迁移可创建扩展；扩展是数据库级对象，普通应用 Down 不应 `DROP EXTENSION`（建议不可逆声明或 DBA 管理）。
- 建列/索引走迁移或 `schema.Builder.Raw`（如 HNSW/IVFFlat）：

```sql
CREATE EXTENSION IF NOT EXISTS vector;
ALTER TABLE "doc" ADD COLUMN "embedding" vector(1536);
CREATE INDEX "idx_doc_embedding" ON "doc" USING hnsw ("embedding" vector_cosine_ops);
```

- 参数经文本/显式转换传入，避免未知 OID 编码问题：`$1::text::vector` 或 `CAST($1 AS vector)`；维度、距离运算符（`<=>`/`<->`/`<#>`）与索引 operator class 必须匹配。
- 带租户过滤的向量查询需检查查询计划与召回效果；核心 `go.mod` 不引入 pgvector 依赖，类型化 `[]float32` 编解码未来放独立可选模块。

## 6. Schema/Migration 边界

- `schema.Builder.Raw(sql)` 是无校验的 DDL 逃生口，调用方负责可信输入与引号；迁移整体包事务、按语句序列计算 SHA-256 checksum，已应用迁移不可修改。
- `CREATE INDEX CONCURRENTLY`、某些扩展操作不能在当前迁移事务中执行；使用独立运维步骤并在应用迁移中保持幂等/版本状态说明。

## 7. 验证配方

`database/pg_advanced_integration_test.go`（构建标签 `integration`）覆盖：

- `pg_notify` 在事务提交后送达、回滚不送达；
- 显式 `regconfig` 生成列 + GIN + 参数化全文查询；
- pgvector 扩展存在时校验基本查询/转换，缺失时明确 `t.Skip`。

运行：

```bash
go test -tags integration ./database -run TestPGAdvancedRecipes -count=1 -v
```
