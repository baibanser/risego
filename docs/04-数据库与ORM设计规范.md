# 文档 04：RiseGo Framework 数据库与 ORM 设计规范

> M0 交付物 · 总纲 §8 展开 + SQL 生成规则 + 迁移策略 · ADR-002/004/005 落地

---

## 0. 文档信息

| 项 | 内容 |
| --- | --- |
| 文档编号 | 04 |
| 版本 | 0.1（M0 初稿） |
| 状态 | 待冻结 |
| 上游依据 | 总纲 §8、附录 B；D05/D07/D10/D18/D19/D20；ADR-002/004/005 |
| 关联文档 | 03（Executor 与 Service 契约）、06（`errs` 错误哨兵） |

---

## 1. 包与分层

- `database`：连接池、`Executor`、`Tx`、QueryBuilder、Schema Builder、Migration。依赖仅：`errs`、pgx（PostgreSQL 驱动入口/内部适配）；公开查询接口自 v1.7.1（ADR-026）起返回 `database.Rows`/`Result`，不再暴露 pgx 类型。
- `orm`：泛型仓储、元数据缓存、Hooks。依赖仅：`errs`、`database`。MUST NOT 依赖根包 `risego`（ADR-001：`Find` 未命中返回 `errs.ErrNotFound`）。
- PostgreSQL 单库（D07；ADR-035：MySQL/SQLite 兼容与 `Dialect` 抽象已移除）。

```text
// 已定
type Executor interface {
	Table(name string) *QueryBuilder
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
}
type Rows interface {
	Next() bool; Scan(dest ...any) error; Err() error; Close()
	Columns() []string; Values() ([]any, error)
}
type Result interface { RowsAffected() int64 }
// *database.DB 与 *database.Tx 均实现（D10 的落点）
```

> 实现演进：v1.0.2 记录的实际 `Executor = Table + Query(pgx.Rows) + Exec(CommandTag)` 已于
> v1.7.1（ADR-026，BREAKING）收敛为 `Rows`/`Result`；`Raw` 保持 Exec 语义（返回受影响行数），
> 行集语义由 `Query`/`QueryRaw` 提供。公开查询接口返回 `database.Rows/Result`，
> ORM 不直接依赖 pgx/pgconn；PG 连接管理入口（Open/New/AfterConnect/Pool/Acquire/TxOption）
> 仍为显式 PostgreSQL 驱动 API。

---

## 2. 数据模型规范（已定）

```text
type User struct {
	orm.Model // ID / CreatedAt / UpdatedAt / DeletedAt
	ID       int64           `db:"id"       json:"id"`
	Username string          `db:"username" json:"username"`
	Email    string          `db:"email"    json:"email"`
	Status   int             `db:"status"   json:"status"`
	Balance  decimal.Decimal `db:"balance"  json:"balance"`
	Profile  datatypes.JSON  `db:"profile"  json:"profile"`
}

func (User) TableName() string { return "user" }
```

1. 表名默认 snake_case **单数**（D20，与 TP5.1 一致，源码已核实 `Loader::parseName` 不变形）；`TableName()` 可覆盖。
2. 金额仅 `decimal.Decimal`；ORM 模型任意 `float32/float64` 字段构造期报错（D18），Schema 校验值遇 float 同样报错。
3. 时间 `time.Time` + `timestamptz` + UTC（D19）；禁止字符串存时间。
4. 主键默认 int64 自增；UUID 需显式 `orm.WithUUIDPK[T]()`。
5. 软删除：`DeletedAt IS NULL` 自动追加，`Unscoped()` 关闭。
6. 时间戳在 Create/Update 路径自动维护；批量 Update 也 MUST 更新 `updated_at`。
7. JSONB 用 `datatypes.JSON`；`.JSONPath()` 查询扩展 P1。
8. v1.7.7：`UpdateByID`/`UpdateByIDs` 拒绝主键、软删除与自动维护时间戳列并固定 SET 列顺序；模型缺少默认时间戳/软删除字段时关闭对应能力（不生成不存在的列条件），显式列覆盖选项缺少对应字段时构造期报错。

### 2.1 时间戳/软删除列名（ADR-004，已定）

- 默认列名：`created_at` / `updated_at` / `deleted_at`（Laravel 风格）。
- TP5.1 默认是 `create_time` / `update_time` / `delete_time`（源码 `TimeStamp.php:31,37`、`SoftDelete.php:213` 已核实）。迁移旧库 MUST 使用覆盖选项：

```text
// 已定（P1，M4 实装）
orm.WithTimestampColumns("create_time", "update_time") // 全局或按模型
orm.WithDeletedAtColumn("delete_time")
```

差异 MUST 写入《TP → RiseGo 迁移对照表》。

---

## 3. 元数据与反射边界（D06，已定）

1. 表名/字段映射/主键/时间戳列**首次使用时**反射解析，结果入 `sync.Map` 缓存，后续零反射。
2. `rise make:model` 可选生成 `TableName()` + `orm.Register[User](meta)` 彻底消除反射路径。
3. 反射仅限结构体 → 列映射；MUST NOT 用于依赖注入、方法名派发、路由扫描。

---

## 4. QueryBuilder（`database` 包，已定）

```text
users, err := db.Table("user").
	Field("id", "username").        // ADR-002：正式名为 Field
	Where("status", 1).
	WhereIn("role", "admin", "staff").
	WhereLike("username", "%tom%").
	OrderBy("id", database.Desc).
	Limit(10).
	Get(ctx)
```

### 4.1 方法语义表

| 组 | 方法 | 语义 | 状态 |
| --- | --- | --- | --- |
| 标识 | `Table` / `Alias` / `Field` | `Field` 为选列正式名；**不提供 `Select` 别名**（ADR-002：TP 的 `select()` 是取多行执行方法，别名会造成误导） | 已定 |
| 条件 | `Where` / `WhereOr` / `WhereIn` / `WhereNotIn` / `WhereNull` / `WhereNotNull` / `WhereBetween` / `WhereLike` / `WhereRaw` | 全部参数化；`WhereRaw` 必须显式绑定 | 已定 |
| 连接 | `Join` / `LeftJoin` / `RightJoin` | 表名列名走标识符校验 | 已定 |
| 聚合 | `Count` / `Sum` / `Avg` / `Max` / `Min` | 返回 `(T, error)`，空集返回 0 | 已定 |
| 排序 | `OrderBy(col, dir)` | 方向为枚举 `database.Asc/Desc`，禁止字符串拼接 | 已定 |
| 分页 | `Page(page, perPage)` / `Paginate` | `Paginate` 额外执行 count | 已定 |
| 写 | `Insert` / `InsertAll` / `Update` / `Delete` / `Increment` / `Decrement` / `Upsert` | `Increment` 原子；金额仍 decimal 运算 | 已定 |
| 返回 | `Get` / `First` / `Find` / `Value` / `Scan(&dst)` | `Get` 返回 `[]map[string]any`（TP 心智）；强类型用 `Scan` | 已定 |
| 限制 | `Limit(n)` / `NoLimit()` | 见 §4.2（ADR-005） | 已定 |
| 逃生口 | `AllowFullTable()` | 解除写操作空条件 panic | 已定 |
| 原生 | `Raw(ctx, sql, args...)` | 仅 Repository 内部，必须参数化 | 已定 |

### 4.2 空值/边界行为（已定）

| 方法 | 边界行为 | 备注 |
| --- | --- | --- |
| `Where(col, val)` | `val == nil` → `IS NULL` | 与 TP5.1 一致（源码 `Builder.php` parseWhereItem 已核实） |
| `Where(cond, args...)` 双参形式 | 仅白名单运算符 | 禁止用户输入进 `cond` |
| `WhereIn(col, vals...)` | 空切片 → 恒假 `1=0` | **TP5.1 实际生成 `IN ('')`**，行为不同，迁移对照表标注 |
| `WhereBetween(col, a, b)` | `a > b` → `errs.ErrInvalid` | |
| `Limit(n)` | `n <= 0` → `errs.ErrInvalid`（ADR-005：总纲「Limit(0) 不限制」废止——与 SQL `LIMIT 0` 空集语义及 TP 行为冲突，且是防全表检查的漏洞） | 无限制读查询用显式 `NoLimit()` |
| 读查询未声明 `Limit`/`Page`/`NoLimit` | 默认生成 `LIMIT 0`，返回**安全空集**（v1.3.3 CORE-004 契约明确化） | 这是框架主动的安全策略：调用方必须显式选择读取范围（单条 `First`/`Find`、分页 `Page`/`Paginate`、全量 `NoLimit`）；框架内部所有读取路径均已显式声明 |
| `Value`/`Get`/`QueryRaw` 返回类型（CORE-003） | 文本类列（VARCHAR/CHAR/TEXT 等）返回 `string`（pgx 原生），JSON/JSONB 与数值类型按 pgx 驱动值返回；ORM UUID 主键列映射为字符串 | BINARY/BYTEA 保持 `[]byte`；NULL → `nil`；未命中记录返回错误 |
| `Update/Delete` 无条件 | panic（防全表误操作；与 TP5.1 抛异常同构，TP 需显式传 `true`） | 逃生口 `AllowFullTable()` |

### 4.3 SQL 生成硬性规则（已定）

1. 值一律参数化（PostgreSQL `$n`，构建期直接输出占位符，v1.7.2 起取消执行期改写，ADR-027）；表名、列名、方向走白名单正则 `^[a-zA-Z_][a-zA-Z0-9_]*$`。`WhereRaw` 的引号/注释/dollar-quoted 内 `?` 视为字面量，真实占位符数量必须与绑定参数一致，不一致返回 `invalid_argument`；`WhereJSONKeyExists` 使用 `jsonb_exists(col, $n)`。
2. 链式对象 MUST NOT 并发复用，每次查询构造新对象。
3. `InsertGetID`：`INSERT ... RETURNING id`。理由修正（ADR-005 注）：不依赖 `lastval()` 的真正原因是**连接池**下它不可靠——PG 的 `lastval()` 本身是会话级、传统连接模型下并不并发不安全（TP5.1 用的 `PDO::lastInsertId` 即连接级），表述已按事实修正。
4. 所有方法接收 `ctx`，用于取消与超时。
5. `WhereIn`/`WhereNotIn` 参数数量上限 5000（超限 `invalid_argument`）；`InsertAll` 按 PostgreSQL 参数上限 65535/列数动态分块（单块 ≤500 行）；`Insert`/`Update` 列顺序按列名排序稳定 SQL 文本（v1.7.4）。

---

## 5. 泛型 ORM（`orm` 包，已定）

```text
repo := orm.New[model.User](db)               // 绑定 Executor（传 tx 即走事务，D10）

u, err := repo.Find(ctx, 100)                 // 未命中 → errs.ErrNotFound（可 errors.Is）
list, err := repo.Query(ctx).
	Where("status", 1).
	OrderBy("id", orm.Desc).
	Limit(10).
	Get()                                     // []model.User

created, err := repo.Create(ctx, &model.User{Username: "tom"})
err = repo.Save(ctx, u)                       // 主键为零值→插入，否则更新（文档必须写明）
err = repo.UpdateByID(ctx, 100, map[string]any{"status": 1})
err = repo.Delete(ctx, 100)
```

1. `Find` 未命中返回 `errs.ErrNotFound`，不返回零值 + nil（ADR-001）。
2. `Create` 回填自增 ID 与时间戳。
3. `Query` 返回 `*orm.Builder[T]`，条件方法与 `database` 同名同义；终结 `Get/First/Paginate`。（v1.4.0 B1：Join/WhereRaw/JSON 系/Or 系/Upsert/Increment/Decrement 透传已落地，见 ADR-017。）
4. 模型事件（P1）：`orm.Hooks[T]` 显式注册 `BeforeCreate/AfterCreate/BeforeUpdate/AfterUpdate/BeforeDelete/AfterDelete`；不靠方法名反射。TP 模型事件对照（`before_insert` 等，源码 `ModelEvent.php`）写入迁移对照表；`Restore` 事件对随软删除恢复能力 v1.1 一并补。失败语义与覆盖矩阵见 §5.1（ADR-037）。
5. `Get` 返回 `[]T` 值切片；关联/预加载：v1 仅 `orm.LoadHasMany` 显式二次查询；v1.7.15 新增 `LoadManyToMany`/`LoadManyToManyStr` 与命名预加载 `Preloader[T]`/`WithPreloader`/`Builder.With`（详见 §5.7）。

### 5.1 模型事件失败语义与覆盖矩阵（ADR-037 / v1.7.15 ADR-038）

| 钩子 | 时机 | 返回 error 的语义 | 注意 |
| --- | --- | --- | --- |
| `Before*` | SQL 执行前 | 中止操作并原样返回错误，SQL 不执行，后续钩子不执行 | 可用于校验/拒绝 |
| `After*` | SQL 执行后 | 原样返回错误，**不会自动回滚**已执行的写入 | 非事务调用下写入已持久化；MUST NOT 当作“未写入”直接重试；需回滚 MUST 在 `DB.Transaction` 内调用并透传错误 |

- 同一类钩子中首个返回 error 的钩子即中止后续同类钩子；钩子 panic 不做 recover，向上传播。
- 触发矩阵（v1.7.15 / ADR-038 起）：`Create`、`Save`（主键零值走 Create；否则走 BeforeUpdate/AfterUpdate）、`Delete`、`Restore` 触发；`CreateAll` 逐项触发 BeforeCreate/AfterCreate；`UpdateByID`/`UpdateByIDs` 仅对存在行逐行触发 BeforeUpdate/AfterUpdate（`UpdateByID` 不存在仍返回 `ErrNotFound`；BeforeUpdate 对 data 涉及列的修改回写 UPDATE）；`DeleteByIDs` 仅对存在行逐行触发 BeforeDelete/AfterDelete；`Builder.Upsert` 先执行 BeforeCreate+BeforeUpdate，SQL 后按 `RETURNING (xmax = 0)` 执行 AfterCreate 或 AfterUpdate（DO NOTHING 冲突未写入不触发 After）；Builder 批量 Update/Delete **不触发**。
- 未注册任何钩子时，`CreateAll`/`UpdateByID`/`UpdateByIDs`/`DeleteByIDs` 保持原单条批量 SQL 路径（不改变性能与部分命中语义）。
- 自动回滚语义仍 MUST 由调用方显式事务 + 错误传播实现，框架不在非事务路径自动补偿。

### 5.7 关联加载、多对多与预加载（v1.7.15）

- `orm.LoadManyToMany[P,C](ctx, childRepo, parents, joinTable, joinParentCol, joinChildCol, parentField)`：中间表 IN 批量查询（500 分块）+ 子表主键 IN 批量查询，按父键分组去重；`LoadManyToManyStr` 为 string/UUID 键变体；子查询遵循 `childRepo` 软删除过滤。
- 命名预加载：`WithPreloader[T](name, fn Preloader[T])` 注册到 `Repository`；查询时 `repo.Query(ctx).With("name").Get/First/Paginate(ctx)` 在映射完成后按 `With` 声明顺序（重复名称只执行一次）调用 `fn(ctx, repo, parents)`；未注册名称返回 `invalid_argument`，错误直接传播。
- `decimal.Decimal` 字段：读路径先经 `driver.Valuer`（如 pgtype.Numeric → 文本）再走 `sql.Scanner`，写路径由 decimal 的 Valuer 支持；无需额外 codec 即可读写 `NUMERIC`。

---

## 6. 分页（已定）

```text
page, err := repo.Query(ctx).Where("status", 1).Paginate(ctx, page, 15)
// page.Items / Total / Page / PerPage / LastPage()
```

- `Paginate` 执行 count + data 两条 SQL，不保证同一快照强一致，文档声明。
- `Paginate` 的 `perPage` 与 `CursorPaginate` 的 `limit` 限定 1..100（v1.7.9），超限返回 `invalid_argument`；脚手架生成 Controller 将 HTTP `per_page` clamp 到 1..100。
- `Total > 10000` 文档推荐 keyset；`Cursor` P1。

---

## 7. 事务（D10，已定）

```text
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	if err := tx.Table("orders").Insert(ctx, orderMap); err != nil {
		return err
	}
	return tx.Table("wallet").Where("user_id", uid).Decrement(ctx, "balance", amount)
})
```

1. 事务显式传参；MUST NOT 经 ctx 隐式携带。
2. 事务内误用 `db`：Debug 构建 `WithTxGuard` 检测并 panic。
3. 闭包 error → 回滚；panic → 回滚后重抛（Recover 转 500）。
4. 提交失败 MUST 返回调用者。
5. 嵌套：`tx.Transaction` 用 `SAVEPOINT`，默认两层，超过三层（创建第 4 层）Warn 告警。错误传播契约（v1.3.3 CORE-005 明确，v1.7.x ADR-037 加固）：
   - 普通内层失败执行 `ROLLBACK TO SAVEPOINT` + `RELEASE SAVEPOINT` 并将错误**返回给调用方**；调用方捕获错误后继续返回 nil → 外层可提交；调用方透传错误 → 外层整体回滚。
   - panic 一律整体回滚并向上传播；v1.7.7 起嵌套层 panic 在重抛前先回滚到本层 SAVEPOINT 并丢弃本层 OnCommit 回调（外层 recover 后提交不会包含内层写入）。
   - 清理失败（`SAVEPOINT` 创建、`ROLLBACK TO SAVEPOINT`、`RELEASE SAVEPOINT` 失败）或内层返回序列化冲突/死锁（40001/40P01，需整事务重试）时，根事务被标记为 **broken** 并不可提交：外层即使捕获错误返回 nil，`DB.Transaction` 也会回滚并返回失败；清理失败的顶层错误为 `internal_error`（cause 链保留原始业务错误与清理错误），普通 40001/40P01 保留 `db.deadlock` 供 `WithRetry` 识别。
6. 隔离级别选项 `database.Isolation(Serializable)`；默认 ReadCommitted。
7. 序列化冲突（40001）提供 `db.WithRetry(3, fn)` 指数退避，仅幂等操作。
8. ctx 取消 MUST 回滚并释放连接（测试覆盖）。
9. 事务后钩子（ADR-003）：`tx.OnCommit(func())`；事件侧 `bus.DispatchAfterCommit(ctx, tx, event)` 显式传 tx，**删除**「检测 ctx 无事务自动派发」语义。
10. 队列事务性投递（v1.4.0 D，ADR-018）：`queue.DispatchTx(ctx, tx, job, opts...)` 在业务事务内直插 `rise_jobs`——任务与业务写同事务原子提交（Transactional Outbox，PostgreSQL）；幂等消费责任边界见 `docs/queue-contract.md`。

---

## 8. Schema 与 Migration（已定）

```text
func Up(s *schema.Builder) {
	s.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.Decimal("balance", 20, 2).Default("0")
		t.JSONB("profile").Nullable()
		t.TimestampsTZ()      // created_at/updated_at timestamptz
		t.SoftDeletesTZ()     // deleted_at timestamptz
	})
}
```

命令：`app migrate / migrate:status / migrate:rollback / migrate:fresh（生产拒绝，--force）`、`rise make:migration`。

1. 版本表 `rise_migrations(version, name, batch, applied_at, checksum)`（v1.7.9 增加 checksum，老表自动补列）。
2. 执行前互斥：PostgreSQL `pg_try_advisory_lock`（多实例测试覆盖，可取消/带等待超时）。
3. 每个迁移必须有 Up + Down；迁移整体包事务（PostgreSQL DDL 可事务化，失败整体回滚）。v1.7.9 起执行前先构建并校验全部迁移（含 checksum/破坏性门禁），任一构建失败不会执行前序 DDL。
4. 每次 Up 构建后计算语句序列 SHA-256 写入 checksum；已应用迁移再次构建 checksum 不一致返回 `conflict` 拒绝执行（老版本 NULL checksum 首次校验时回填）。
5. 迁移锁等待超时可用 `(*Runner).WithLockTimeout(d)` 配置（不截断迁移执行阶段）：advisory lock 等待超时返回 `timeout`。
5.1（v1.7.11）迁移名称必须非空且唯一；版本表存在已应用但不在当前迁移清单的记录时返回 `conflict`；Rollback/Fresh 执行 Down 前复核已应用 checksum（空 checksum 旧记录兼容放行），不一致返回 `conflict`。
6. 破坏性操作文件名标 `_destructive`，执行需 `--allow-destructive`。
7. 不可逆迁移文件头 `// irreversible: true`，rollback 拒绝并提示。
8. 迁移文件仅 DDL 与必要回填；业务数据迁移走 `db:seed` 或独立脚本。

---

## 9. 连接池与运行参数（已定）

| 项 | 默认 | 说明 |
| --- | --- | --- |
| MaxConns | 20 | 配置样例给出 CPU×副本公式（v1.7.9 起 `database.Open` 显式落地，显式参数优先） |
| MinConns | 2 | 防冷启动抖动（显式 `MaxConns` 更小时默认下限收敛到 `MaxConns`） |
| ConnMaxLifetime | 30m | 兼容 PGBouncer |
| 查询超时 | 默认不强制 | 调用方 ctx 或显式 `database.WithQueryTimeout(d)`（默认 0 关闭；Rows 在 Close 时释放派生 ctx） |
| 慢 SQL 阈值 | 200ms | Warn 结构化日志（table/op/duration_ms/占位 SQL）+ 指标；`database.WithSlowQueryThreshold` 可调；ORM 读写经 `ObservedExecutor` 统一观测（v1.7.5） |
| SQL 日志 | 仅 Debug | 参数脱敏（S18） |
| 启动重试 | 默认 0（不重试） | 显式 `Options.ConnectRetries` + `Options.ConnectRetryBackoff` 开启；运行期不静默重试 |

所有 SQL MUST 携带 ctx；MUST NOT 用 `context.Background()` 执行查询。

- 连接池统计：`database.DB.PoolStats()` 返回 used/idle/max。
- 错误映射：唯一冲突（23505）→ `db.unique_violation`，序列化冲突/死锁（40001/40P01）→ `db.deadlock`；`WithRetry` 识别规范错误与 40001/40P01。
- 健康检查与关闭：`DB.Ping` 走 pgx 连接池 Ping；`DB.Close` 关闭连接池并等待 OnCommit 有界队列排空。

---

### 9.1 数据层错误与批量写入补充（v1.7.7）

- `InsertAll` 在执行前校验首行列非空与全部行列键集合一致，避免除零 panic 与写到中途失败产生部分批次；
  分批写入跨批非原子，需整体原子请置于事务内。
- `QueryBuilder.First/Value`、`DB/Tx.Query/Exec` 统一返回 `*errs.Error`；`wrapDB` 透传所有已标准化错误。
- `QueryBuilder.InsertGetID` 纳入 TxGuard 与慢查询/指标观测。
- 队列 `RetryFailed` 在单事务内恢复 `max_attempts/priority/trace_id`（`FailedJob.TraceID` 可读取）。
- 慢查询日志与指标使用 `WithSlowQueryThreshold` 配置阈值（`metrics.ObserveDBQueryWithSlowThreshold`）。
- RBAC 权限缓存（v1.7.9）：`NewStoreWithCache` 仅限单实例且共用同一 Store 实例，写操作只清空本实例缓存；多实例/多进程必须使用实时查库的 `NewStore` 或应用自建共享失效机制。
- OnCommit 执行器（v1.7.9）：`database.New`/`NewFromQueryExecer` 默认启用有界执行器（Workers=2、Queue=256，可用 `WithOnCommitConfig` 覆盖）；队列满丢弃并记日志，`DB.Close` 默认 5s 宽限排空；仍为进程内尽力交付，关键持久事件使用 `queue.DispatchTx`。

## 10. 附录：TP → RiseGo 迁移对照表（M1 产出初版，本文档预登记行）

| TP5.1 | RiseGo | 行为差异 |
| --- | --- | --- |
| `field('id,name')` | `Field("id","name")` | 一致 |
| `select()`（取多行） | `Get(ctx)` | TP `select` 是执行；RiseGo 无 `Select` 方法（ADR-002） |
| `where('x', null)` → `IS NULL` | `Where("x", nil)` | 一致 |
| `whereIn(x, [])` → `IN ('')` | `WhereIn` 空切片 → `1=0` | 差异（更安全），对照表标注 |
| `limit(0)` → `LIMIT 0`（空集） | `Limit(0)` 报错；`NoLimit()` 显式 | 差异（ADR-005） |
| `delete()` 无条件抛异常；`delete(true)` 放行 | 无条件 panic；`AllowFullTable()` 放行 | 同构 |
| 时间戳列 `create_time/update_time` | `created_at/updated_at`，可覆盖 | 差异（ADR-004） |
| 软删除列 `delete_time` | `deleted_at`，可覆盖 | 差异（ADR-004） |
| 模型事件 `before_insert` 等（独立于 Hook） | `orm.Hooks[T]` 显式注册 | 命名差异 |
| `getLastInsID`（PDO lastInsertId） | `InsertGetID`（`RETURNING id`） | 实现不同，语义一致 |
| `input('id')` 默认 param（route > post > get） | `ctx.Input` 固定 body > form > query > path | 顺序差异（ADR-006），文档 03 §8.4 |

## 11. doctest 示例（可编译，纳入 §13.6 门禁）

```go
package dbdoc

import (
	"fmt"

	"github.com/baibanser/risego/database"
)

// ExampleQuery 演示 QueryBuilder 构建（Build 为纯函数，离线可测；
// 标识符白名单校验 + 双引号包裹，值全参数化，S01）。
func ExampleQuery() {
	sql, args, err := database.NewQueryBuilder("user").
		Field("id", "username").
		Where("status", 1).
		WhereLike("username", "%tom%").
		OrderBy("id", database.Desc).
		Limit(10).
		Build()
	fmt.Println(sql, args, err)
}
```

