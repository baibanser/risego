# ADR-019：数据库方言体系集中化批次 C

- 状态：已采纳
- 日期：2026-12-12（v1.4.0 第三梯队 C「数据库适配层成熟」）
- 影响文档：database、schema、migrate、auth/rbac、docs/db-dialects.md、docs/04

## 背景

规划文档（v1.4.0 C 方向）要求「方言差异集中到明确的 Dialect 能力接口」
与「三库契约一致表」。探查发现 **5 处方言知识副本**（schema.q 引号、
migrate.ensureTable 三方言硬编码 DDL、rbac.EnsureTables 类型切换——
其 MySQL 分支零测试盲区、normalizeDriverValue/commandTag 双份逐行
重复）与 **2 处未文档化差异**（WhereJSONContains/KeyExists 对三库统一
渲染 PG-only 操作符；docs/04 三处 PG 视角过时表述）。

## 决策

1. **副本消除为主，不动 Dialecter 接口与 toSQL/占位符机制**：Dialecter
   扩展（toSQL/引号进接口）会波及 query.go 与两个 adapter——其行为仅
   integration 覆盖（本地盲区），收益（消除 if 分支）不抵回归风险；
   v1.4.0 后续评估。占位符机制（orm/rbac/cache 三套 ph 并存）行为正确，
   保持现状。
2. **schema.q 复用 database.QuoteIdent**（C1a）：消除本地 backtick
   第二份实现；PG/MySQL 渲染断言逐字通过。
3. **migrate/rbac EnsureTables 走 schema.Builder 渲染**（C1b/C1c）：
   消除第三/第四份类型映射副本；新增 `Table.PrimaryKey`（复合主键）、
   `Table.TimestampTZNow`（raw def 走 mapDefault 路径——`Column.Default`
   会把 now() 当字符串字面量加引号）、`schema.NewBuilder` 生产构造器。
   rbac MySQL 分支零测试盲区由此消除（渲染断言覆盖三方言）。
4. **JSON Contains/KeyExists 非 PG 守卫报错**（C2）：PG-only 能力此前
   对 MySQL/SQLite 照样渲染——MySQL 生成无效 `@>` SQL，SQLite 下
   `col ? key` 与占位符机制冲突。守卫消息含当前方言名与
   docs/db-dialects.md 指引。
5. **normalizeDriverValue/commandTag 去重**（C1d）：抽为 database 包
   导出函数（`NormalizeDriverValue`/`CommandTagFromSQL`），逻辑逐行
   移动不改行为（MySQL/SQLite 行为仅 integration 覆盖，CI 兜底）。
6. **docs/db-dialects.md 契约一致表**：三库 × 功能矩阵，三类标注
   （一致/文档化差异/PG-only），每行附代码位置；后续版本随批次更新。

## 拒绝项 / 顺延项

- **Dialecter 接口扩展（toSQL/引号/占位符进接口）**：拒绝——回归盲区
  （见决策 1），v1.4.0 后续评估。
- **占位符机制统一**（orm ph/rbac ph/cache 直写 $n）：拒绝——行为正确，
  SQLite 引擎原生支持 $n 参数名；统一需动 toSQL 出口契约。
- **MySQL/SQLite JSON 路径真执行测试**：顺延——本地无 Docker，CI
  integration 已含 PG 真执行；MySQL/SQLite JSON 路径仅渲染断言。
- **cache/session PG 分支真库测试**：顺延——无 integration 文件，
  随 v1.4.0 后续批次补。

## 影响

- 公开 API 新增：`database.CommandTagFromSQL`、`database.NormalizeDriverValue`、
  `schema.NewBuilder`、`schema.Table.PrimaryKey`、`schema.Table.TimestampTZNow`
  （api-surface 已登记）。
- 行为变更：WhereJSONContains/OrJSONContains/WhereJSONKeyExists 非 PG
  → invalid_argument（此前渲染无效 SQL——无正确消费者，不受影响）。
- 行为微调：rbac 四表 SQLite 下 BIGINT 列（原 INTEGER）——类型亲和
  等价；migrate/rbac DDL 文本经 schema 渲染（列语义逐列等价）。
- docs/04 §4.3/§8 过时表述修正（方言中立化）。
