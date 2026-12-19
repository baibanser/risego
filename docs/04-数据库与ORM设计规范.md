# 文档 04：RiseGo Framework 数据库与 ORM 设计规范

> 现行设计规范 · 总纲 §8 展开 + SQL 生成规则 + 迁移策略 · ADR-002/004/005 落地

---

## 0. 文档信息

| 项 | 内容 |
| --- | --- |
| 文档编号 | 04 |
| 版本 | 1.7.20（现行，随框架版本更新） |
| 状态 | 现行（持续维护，M0 初稿已作废） |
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
4. 模型类型参数 `T` MUST 为结构体值类型；`orm.New[*T]` 等指针模型类型在构造期报错并提示使用 `orm.New[T]`（R-02）。
5. 驱动值映射：有符号整型字段（`int/int8/int16/int32/int64`）接受驱动有符号整数及安全范围内无符号整数，按目标位宽检查溢出；无符号整型字段拒绝负值并检查位宽；字符串到整型仍拒绝，float 字段在构造期拒绝（D18）。PostgreSQL `SMALLINT`（`int2` → `int16`）据此映射到 Go `int` 等字段（R-01）。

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
| 条件 | `Where` / `WhereOr` / `WhereIn` / `WhereNotIn` / `WhereNull` / `WhereNotNull` / `WhereBetween` / `WhereLike` / `WhereRaw` / `WhereGroup(fn)` / `WhereOrGroup(fn)` | 全部参数化；`WhereRaw` 静态片段可无参数，含 `?` 时必须与绑定参数数量一致；`WhereGroup`/`WhereOrGroup` 生成括号分组，空分组（回调未添加任何条件）返回 `invalid_argument`（ADR-043/ADR-055） | 已定 |
| 子查询条件 | `WhereInSubquery(col, sub)` / `WhereNotInSubquery(col, sub)` / `WhereExists(sub)` / `WhereNotExists(sub)` / `WhereColumn(col, op, otherCol)` | 子查询冻结并要求显式 `Limit`/`Page`/`NoLimit`；`WhereColumn` 运算符复用 Join 白名单；OR 组合使用 `WhereOrGroup`（ADR-045） | 已定 |
| CTE | `With(name, sub)`（ORM 透传 `WithCTE`） | 非递归；名称白名单/去重；参数与主查询共享连续占位符；写路径与聚合拒绝（ADR-045） | 已定 |
| 复合查询 | `Union(other)` / `UnionAll(other)` 返回 `CompoundQuery`（`OrderBy`/`Limit`/`Page`/`NoLimit`/`Build`/`SQL`/`Query`/`Get`） | 分支冻结并括号包裹；分支需显式行数范围；顶层默认 `LIMIT 0`；不接受行锁；执行配置取首个分支（ADR-045） | 已定 |
| 窗口 | `WindowFunc` 枚举 + `NewWindow(fn, col)`（`.Offset/.PartitionBy/.OrderBy/.As/.RowsBetween/.RangeBetween`）+ `SelectWindow(expr)` | 仅允许 SELECT 列表；函数白名单；别名必填；列/偏移校验；`ROWS/RANGE BETWEEN` 固定 frame 边界校验（起终点顺序、非负偏移；RANGE 带偏移要求恰一个 ORDER BY）；`Count`/聚合遇窗口或 CTE 返回 `invalid_argument`（ADR-045/ADR-047） | 已定 |
| 分组/锁 | `Distinct(cols...)` / `GroupBy(cols...)` / `Having(col, val)` / `HavingRaw(sql, args...)` / `ForUpdate()` / `ForShare()` | `Distinct(cols...)` 生成 `DISTINCT ON`；`Having` 支持比较/NULL，聚合表达式用 `HavingRaw`；行锁须在事务内使用（ADR-043） | 已定 |
| 连接 | `Join` / `LeftJoin` / `RightJoin` | 表名列名走标识符校验 | 已定 |
| 聚合 | `Count` / `Sum` / `Avg` / `Max` / `Min` | 返回 `(T, error)`，空集返回 0 | 已定 |
| 排序 | `OrderBy(col, dir)` | 方向为枚举 `database.Asc/Desc`，禁止字符串拼接 | 已定 |
| 分页 | `Page(page, perPage)` / `Paginate` | `Paginate` 额外执行 count | 已定 |
| 写 | `Insert` / `InsertAll` / `Update` / `Delete` / `Increment` / `Decrement` / `Upsert` | `Increment` 原子；金额仍 decimal 运算 | 已定 |
| 返回 | `Get` / `First` / `Find` / `Value` / `Scan(&dst)` | `Get` 返回 `[]map[string]any`（TP 心智）；强类型用 `Scan` | 已定 |
| 限制 | `Limit(n)` / `NoLimit()` | 见 §4.2（ADR-005） | 已定 |
| 逃生口 | `AllowFullTable()` | 解除写操作空条件 panic | 已定 |
| 原生 | `Raw(ctx, sql, args...)` | 仅 Repository 内部，必须参数化 | 已定 |
| 原生类型化 | `database.QueryAs[T](ctx, exec, sql, args...)` / `database.Scan[T](rows)` | 按 `db` 标签/snake_case 映射结构体切片（嵌入展平），支持标量/time/scanner/Valuer；未知列忽略，列级错误带上下文 | 已定（ADR-043） |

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
| 子查询/CTE/UNION 分支未显式声明行数 | 构建期 `invalid_argument`（避免默认 `LIMIT 0` 静默空集） | 调用 `Limit`/`Page`/`NoLimit`；顶层查询仍默认 `LIMIT 0`（ADR-045） |
| 匿名/子查询行锁 | 子查询/CTE/UNION 分支含 `ForUpdate`/`ForShare` → `invalid_argument` | PostgreSQL UNION 不支持行锁；行锁仅顶层 |
| `Count`/`Sum`/`Avg`/`Max`/`Min` 遇 CTE/窗口 | `invalid_argument`（不静默忽略语义） | 复合/窗口查询通过 `Get`/`QueryAs[T]` 或先落入 CTE 再统计（ADR-045） |
| 写操作遇 CTE | `invalid_argument`（Insert/InsertAll/Update/Delete/Upsert/Increment/Decrement） | CTE 仅支持读查询（ADR-045） |

### 4.3 SQL 生成硬性规则（已定）

1. 值一律参数化（PostgreSQL `$n`，构建期直接输出占位符，v1.7.2 起取消执行期改写，ADR-027）；表名、列名、方向走白名单正则 `^[a-zA-Z_][a-zA-Z0-9_]*$`。`WhereRaw` 的引号/注释/dollar-quoted 内 `?` 视为字面量，真实占位符数量必须与绑定参数一致（无占位符静态片段允许空参数），不一致返回 `invalid_argument`；`WhereJSONKeyExists` 使用 `jsonb_exists(col, $n)`。
2. 链式对象 MUST NOT 并发复用，每次查询构造新对象。
3. `InsertGetID`：`INSERT ... RETURNING id`。理由修正（ADR-005 注）：不依赖 `lastval()` 的真正原因是**连接池**下它不可靠——PG 的 `lastval()` 本身是会话级、传统连接模型下并不并发不安全（TP5.1 用的 `PDO::lastInsertId` 即连接级），表述已按事实修正。
4. 所有方法接收 `ctx`，用于取消与超时。
5. `WhereIn`/`WhereNotIn` 参数数量上限 5000（超限 `invalid_argument`）；`InsertAll` 按 PostgreSQL 参数上限 65535/列数动态分块（单块 ≤500 行）；`Insert`/`Update` 列顺序按列名排序稳定 SQL 文本（v1.7.4）。
6. 渲染上下文（v1.7.18，ADR-045）：一条最终 SQL 只有一个 `renderCtx`（Builder + 占位符状态 + 参数切片）；CTE、子查询、UNION 分支、HAVING/WHERE 共享上下文并按最终 SQL 文本顺序连续编号；禁止先渲染子 SQL 再拼接。`buildWherePh` 从已有编号继续（如 Update SET 后接带子查询的 WHERE）。
7. CTE 非递归且有序渲染；`With` 名称走白名单并去重；子查询/CTE/UNION 分支冻结快照并要求显式行数范围；窗口表达式仅支持枚举函数 + PARTITION BY + ORDER BY + 必填别名 + 可选固定 `ROWS/RANGE BETWEEN` frame（`WindowFrameBound` 构造器，非负偏移仅字面量输出、不绑定参数；RANGE 数值偏移要求恰一个 ORDER BY，列类型匹配留执行期），不绑定任意值；未知条件类型渲染返回错误。ORM `Builder` 透传子查询条件与 `WithCTE`（`With` 保留给命名预加载器）。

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
2. `Create` 回填自增 ID 与时间戳；带 `default:"<literal>"` 标签的字段在 Create 时若为零值则省略该列（由数据库 DEFAULT 生效，并经 `INSERT ... RETURNING` 回填模型；R-05/ADR-042）。`Save` 更新路径仍写全列（可显式清零）；`CreateAll` 仅当某 default 列在全部行均为零值时省略（混合零/非零行保留该列，不逐行回填）。
3. `Query` 返回 `*orm.Builder[T]`，条件方法与 `database` 同名同义；终结 `Get/First/Paginate`。（v1.4.0 B1：Join/WhereRaw/JSON 系/Or 系/Upsert/Increment/Decrement 透传已落地，见 ADR-017。）
4. 模型事件（P1）：`orm.Hooks[T]` 显式注册 `BeforeCreate/AfterCreate/BeforeUpdate/AfterUpdate/BeforeDelete/AfterDelete`；不靠方法名反射。TP 模型事件对照（`before_insert` 等，源码 `ModelEvent.php`）写入迁移对照表；`Restore` 事件对随软删除恢复能力 v1.1 一并补。失败语义与覆盖矩阵见 §5.1（ADR-037）。
5. `Get` 返回 `[]T` 值切片；关联/预加载：显式 `Load*` 批量二次查询、命名预加载 `Preloader[T]`/`WithPreloader`/`Builder.With`（v1.7.15），以及声明式关系 `WithHasMany`/`WithHasOne`/`WithBelongsTo`/`WithManyToMany` + `Preload`/`WithAutoPreload`（默认关闭）与请求级 `TrackNPlusOne` 追踪器（ADR-046；详见 §5.7/§5.8）。

### 5.1 模型事件失败语义与覆盖矩阵（ADR-037 / v1.7.15 ADR-038）

| 钩子 | 时机 | 返回 error 的语义 | 注意 |
| --- | --- | --- | --- |
| `Before*` | SQL 执行前 | 中止操作并原样返回错误，SQL 不执行，后续钩子不执行 | 可用于校验/拒绝 |
| `After*` | SQL 执行后 | 原样返回错误，**不会自动回滚**已执行的写入 | 非事务调用下写入已持久化；MUST NOT 当作“未写入”直接重试；需回滚 MUST 在 `DB.Transaction` 内调用并透传错误 |

- 同一类钩子中首个返回 error 的钩子即中止后续同类钩子；钩子 panic 不做 recover，向上传播。
- 触发矩阵（v1.7.15 / ADR-039）：`Create`、`Save`（主键零值走 Create；否则走 BeforeUpdate/AfterUpdate）、`Delete`、`Restore` 触发；`CreateAll` 逐项触发 BeforeCreate/AfterCreate；`UpdateByID`/`UpdateByIDs` 仅对存在行逐行触发 BeforeUpdate/AfterUpdate（`UpdateByID` 不存在仍返回 `ErrNotFound`；BeforeUpdate 对 data 涉及列的修改回写 UPDATE，未修改的列含 nil 保留原值）；`DeleteByIDs` 仅对存在行逐行触发 BeforeDelete/AfterDelete；`Builder.Upsert` **不触发**（保持 ADR-037 契约）；Builder 批量 Update/Delete **不触发**。
- 未注册任何钩子时，`CreateAll`/`UpdateByID`/`UpdateByIDs`/`DeleteByIDs` 保持原单条批量 SQL 路径（不改变性能与部分命中语义）。
- 自动回滚语义仍 MUST 由调用方显式事务 + 错误传播实现，框架不在非事务路径自动补偿。

### 5.7 关联加载、多对多与预加载（v1.7.15）

- `orm.LoadManyToMany[P,C](ctx, childRepo, parents, joinTable, joinParentCol, joinChildCol, parentField)`：中间表 IN 批量查询（500 分块）+ 子表主键 IN 批量查询，按父键分组去重；`LoadManyToManyStr` 为 string/UUID 键变体；子查询遵循 `childRepo` 软删除过滤。
- 命名预加载：`WithPreloader[T](name, fn Preloader[T])` 注册到 `Repository`；查询时 `repo.Query(ctx).With("name").Get(ctx)` / `.First(ctx)` / `.Paginate(ctx, page, perPage)` 在映射完成后按 `With` 声明顺序（重复名称只执行一次）调用 `fn(ctx, repo, parents)`；未注册名称在空结果同样返回 `invalid_argument`，全部名称先校验再执行，错误直接传播。
- `decimal.Decimal` 字段：读路径先经 `driver.Valuer`（如 pgtype.Numeric → 文本）再走 `sql.Scanner`，写路径由 decimal 的 Valuer 支持；无需额外 codec 即可读写 `NUMERIC`。
- 声明式关系（v1.7.18，ADR-046）：`WithHasMany[T,C](field, parentKeyField, childFKCol, childRepo)`、`WithHasOne[T,C](field, parentFKField, relatedKeyCol, childRepo)`、`WithBelongsTo[T,C](field, parentFKField, relatedKeyCol, childRepo)`、`WithManyToMany[T,C](field, parentKeyField, joinTable, joinParentCol, joinChildCol, childRepo)` 在 `New` 构造期校验并保存字段索引/加载闭包（不进入 `metaCache`）；关系字段必须导出且带 `db:"-"`，HasMany/M2M 类型精确为 `[]C`、HasOne/BelongsTo 为 `*C`；父键仅支持有符号整数或 string；子列/中间表/重复字段非法在构造期 panic（`invalid_argument`）。
- 自动/显式预加载：`WithAutoPreload[T]()` 开启仓储默认自动加载（默认关闭）；`Builder.Preload(fields...)` 显式选择、`WithAutoPreload()`/`WithoutAutoPreload()` 覆盖仓储默认。`Get`/`First`/`Paginate`/`CursorPaginate` 统一加载计划：自动关系（声明序）→ 显式 `Preload`（调用序去重）→ `With` 命名预加载器；全部名称先校验（未声明/未注册返回 `invalid_argument`），空结果只校验不执行；`First` 无行先校验名称再返回 `ErrNotFound`。
- 加载执行：关系加载复用现有 `Load*`（string/UUID 键走 `*Str`），加载时把子仓储执行器重绑到父 `Repository.exec`（同一 tx/DB），并禁用子仓储自动关系/已声明关系（仅加载直接关系一层，避免递归）；HasMany/M2M 无匹配字段为空非 nil 切片，HasOne/BelongsTo 无匹配为 nil。加载错误直接返回；已执行加载器的内存修改不回滚。
- 投影与事务约束：使用 `Field`/`Distinct`/`GroupBy`/`Having`/`HavingRaw`/`Join` 等自定义投影同时请求关系加载时返回 `invalid_argument`（防止父键未选中/非完整模型）；`Count`/Upsert/写操作不加载关系；事务内关系查询继承父执行器。
- N+1 观测（`orm/nplusone.go`）：`TrackNPlusOne(ctx, opts...)` 写入请求级 tracker；`Report()` 返回 `QueryCount` 与按表+归一化 SQL 形态聚合的 `Groups`（`Fingerprint` 不含参数值，`MaxArgs`、`Executions`、`Suspicious`），默认阈值 5、最大参数数 2、最多 256 个指纹组；只采集 `Repository.queryRows` 读路径（Get/First/Paginate/Cursor/Find/Load*/预加载），不采集写操作、`Count` 与原生 `DB.Query/Raw`；只报告不阻断、线程安全。
- 键边界修复：`keyAt` 无符号整数安全转换/溢出返回 `invalid_argument`；所有 `Load*` 及声明式关系统一跳过零值父键（不发 SQL）；子外键列缺失在加载校验阶段（含空父集合）报错。

### 5.8 多租户行级自动隔离（v1.7.18，ADR-048）

启用方式：仓储构造时显式声明租户列（列对应字段须为 `string` 或 `tenant.ID`，构造期校验；主键/软删除/时间戳列不可作为租户列）：

```text
repo := orm.New[Order](db, orm.WithTenantColumn[Order]("tenant_id"))
ctx  = tenant.WithID(ctx, "tenant-a")   // 来自 middleware.TenantFromClaim / RequireTenant / 自定义认证
orders, err := repo.Query(ctx).Where("status", 1).Get(ctx)
```

- fail-closed：租户仓储所有读写路径先 `tenant.Require(ctx)`；缺失/非法租户返回 `unauthorized`（401）且不执行 SQL，不回退默认租户；构造查询 ctx 与终结调用 ctx 租户不一致返回 `invalid_argument`。
- 读隔离：`Repository.Query(ctx)` 自动注入主表租户 `ScopeWhere`，条件包裹在全部用户条件之外以 AND 渲染，`WhereOr`/`WhereOrGroup` 无法绕过；`Unscoped()` 只移除软删除过滤，不移除租户条件；`Find`/`Count`/`Paginate`/`CursorPaginate`/聚合与关联子查询全部继承。
- 写隔离：`Create`/`CreateAll` 自动填充零值租户字段并写入模型（Before/AfterCreate 钩子可见，钩子篡改租户返回 `forbidden`；显式非空不一致返回 `forbidden` 403）；`Save` 从 SET 排除租户列并追加租户 WHERE；`UpdateByID(s)` 禁止更新租户列并追加租户条件（跨租户 0 行 → `ErrNotFound`）；`Delete`/`DeleteByIDs`/`Restore` 追加租户条件；`Upsert` 要求 `conflictCols` 包含租户列、`updateCols` 不含租户列、数据租户一致/自动填充；`Increment`/`Decrement` 禁止租户列。
- 关联加载：`Load*`/声明式关系/命名预加载使用子仓储自身的租户配置；子仓储缺失租户同样失败关闭，事务内重绑父执行器时保留租户绑定。
- Join 边界：主表自动隔离；`Join`/`LeftJoin`/`RightJoin` 不猜测被连接表列名，须用 `Builder.ScopeWhere("别名/表.tenant_id", tenantID)` 或 `database.QueryBuilder.ScopeWhere` 给连接表加受保护条件。
- 数据层：`(*database.QueryBuilder).ScopeWhere(col, val)` 提供通用受保护 AND 条件；`Clone` 深拷贝作用域条件；写操作空条件 panic 契约保持不变（作用域条件不替代显式业务条件）。无 WHERE 的 `Insert`/`InsertGetID`/`InsertAll` 携带 `ScopeWhere` 返回 `invalid_argument`；`Upsert` 要求每个 `ScopeWhere` 列同时出现在 `data` 与 `conflictCols` 且值匹配（否则 `invalid_argument`，防止冲突键绕过作用域；N-02/ADR-055）。
- 跨层边界：缓存/队列/幂等键通过 `tenant.Scope(tid, parts...)`（`idempotency.WithScope`）与 `tenant.UniqueKey(tid, key)` 做租户命名空间；框架不对任意 key 隐式改写；原生 `DB.Query/Raw/Exec` 与中间表关联须调用方显式保证租户条件；后台任务/CLI 使用租户仓储时须在任务 ctx 携带租户。

### 5.9 ORM 变更列、乐观锁与类型化写路径（v1.7.18，ADR-049）

#### 写路径决策矩阵（N-07/ADR-055）

| 场景 | 推荐 API | 钩子 | 版本化仓储 | 关键约束/陷阱 |
| --- | --- | --- | --- | --- |
| 新建单行（回填 ID/时间戳/默认值） | `Repository.Create` | Before/AfterCreate | 不涉及 | 自动填充租户；`default` 零值列省略并由 RETURNING 回填 |
| 批量新建 | `Repository.CreateAll` | 逐行 Before/AfterCreate | 不涉及 | 自动填充租户；default 仅全部行零值时省略，不逐行回填 |
| 持有完整模型保存/插入 | `Repository.Save` | 主键零值走 Create，否则 Before/AfterUpdate | 以模型版本字段为期望版本并回填 | 全列更新（可显式清零）；租户列不入 SET |
| 读-改-写只写差异列 | `UpdateChanged(ctx,id,before,after,opts...)` | Before/AfterUpdate；无变化不执行/不触发 | 必须传 `ExpectVersion(v)` | before/after 须独立快照（浅拷贝共享问题）；排除主键/软删除/时间/租户/版本列 |
| 部分字段补丁/显式 NULL | `UpdatePatch(ctx,id,p,opts...)` | 加载完整行后 Before/AfterUpdate | 必须传 `ExpectVersion` | `Optional[T]` 三态；仅写已设置列，`Null()` 写 SQL NULL |
| 按布尔掩码更新模型字段 | `UpdateFields(ctx,id,model,fields,opts...)` | 加载完整行后 Before/AfterUpdate | 必须传 `ExpectVersion` | `FieldsOf[T,M](&Mask{...})`；全 false/非 bool/禁改列报错 |
| 按列 map 动态更新单 ID | `UpdateByID(ctx,id,data)` | 有钩子时逐行 Before/AfterUpdate；无钩子走 raw | 必须 `data["version"]` 作为期望版本且不入 SET | 0 行返回 `ErrNotFound`；禁止更新租户列 |
| 按 ID 集合批量更新 | `UpdateByIDs(ctx,ids,data)` | 有钩子时仅存在行逐行触发 | 拒绝（`invalid_argument`） | 部分命中不报错返回行数；批量部分成功语义；禁止租户列 |
| 原子增减整型列 | `Builder.Increment/Decrement(ctx,col,amount)` | 不触发 | 拒绝（`invalid_argument`） | `amount>0`；空条件 panic；禁止租户列；金额用 decimal 计算后走 Update |
| 插入或冲突更新 | `Builder.Upsert(ctx,data,conflictCols,updateCols)` | 不触发 | 拒绝（`invalid_argument`） | 租户仓储要求 `conflictCols` 含租户列、`updateCols` 不含租户列、数据租户一致/自动填充；`ScopeWhere` 列须同时进入 `data` 与 `conflictCols` 且值匹配，否则 `invalid_argument` |
| 删除/批量删除/恢复 | `Delete` / `DeleteByIDs` / `Restore` | Delete/Restore 触发；DeleteByIDs 仅存在行逐行触发 | 不参与版本校验 | 追加租户条件；DeleteByIDs 部分命中返回行数 |
| 批量/性能/跨表写逃生口 | `database.QueryBuilder` | 不触发 ORM 钩子 | 不感知版本列 | 不自动注入租户；多租户须显式 `ScopeWhere`（仅带 WHERE 路径；Insert/InsertAll/Upsert 携带 ScopeWhere 返回 `invalid_argument`） |

推荐顺序：常规类型化更新优先 `UpdateChanged`/`UpdatePatch`/`UpdateFields`；需要按列 map 动态改写时用 `UpdateByID`，后台批量任务用 `UpdateByIDs`；`Increment/Decrement`、`Builder.Upsert` 仅作为无钩子/非版本化显式性能路径；底层 `database.QueryBuilder` 须显式接受无钩子/无版本/无自动租户边界。

- **乐观锁版本列（显式启用）**：`orm.New[T](exec, orm.WithVersionColumn[T]("version"))`；列字段须为整型且不能是主键/软删除/时间戳/租户列（构造期 panic）。未配置时所有既有写方法 SQL/行为保持不变。
  - `Save` 更新以模型当前版本字段为期望版本；版本列不入 SET，SQL 追加 `version = version + 1` 与 `AND version = expected`，成功后经 `RETURNING version` 回填模型实际版本（先回填版本再执行 `AfterUpdate`）。
  - `UpdateByID` 在版本化仓储要求 `data["version"]` 作为期望版本（不入 SET；缺失/非整型/负数 `invalid_argument`）；`UpdateByIDs`、Builder `Upsert`/`Increment`/`Decrement` 返回 `invalid_argument`（避免绕过版本递增）。
  - 0 行时：存在同租户/未软删行返回 `errs.ErrConflict`（409，Meta `reason=version_conflict`、`column`），不存在/软删除/跨租户返回 `errs.ErrNotFound`；分类依赖失败后补充存在性查询（存在竞态，仅错误语义）。
  - `Delete`/`Restore` 不参与版本校验；钩子不得修改版本列（`BeforeUpdate` 见旧版本，冲突不调用 `AfterUpdate`）。
- **类型化写 API（增量导出）**：
  - `WriteOption` + `ExpectVersion(v int64)`；版本化仓储使用新 API 必须显式传 `ExpectVersion`，非版本化仓储传 `ExpectVersion` 返回 `invalid_argument`。
  - `(*Repository[T]).UpdateChanged(ctx, id, before, after *T, opts ...WriteOption) (int64, error)`：比较 before/after 快照，仅写差异列（排除主键/软删除/创建与更新时间/租户/版本列）；校验主键一致非零且与 id 一致、租户一致、不得直接改版本；无变化返回 `(0,nil)` 不执行 SQL/不触发钩子；`BeforeUpdate` 后按基线重算差异（含钩子修改；钩子改回原值则不计入），有差异才追加 `updated_at`；成功后回填版本/`updated_at` 并执行 `AfterUpdate`。调用方须注意浅拷贝共享 slice/map/指针与 `reflect.DeepEqual` 语义，建议使用独立快照/重新加载。
  - `Optional[T]` 三态（零值/`None` 未设置、`Some(v)`、`Null()` 显式 SQL NULL；`IsSet/IsNull/Get`）；`PatchOf[T,P](&PatchStruct{...}) *Patch[T]` + `UpdatePatch(ctx, id, p, opts...)`：补丁字段须为 `Optional[...]`（支持匿名嵌入展平，`db:"-"` 跳过；未知/重复/禁改/类型不符报错），仅写已设置列，`Null` 写 SQL NULL；带钩子路径加载完整行、应用补丁、执行 `BeforeUpdate` 并仅回写补丁列（保持显式 NULL）。
  - `FieldsOf[T,M](&Mask{...}) *FieldSet[T]` + `UpdateFields(ctx, id, model, fields, opts...)`：bool 掩码为 true 的模型字段写入，全 false/非 bool/禁改列报错；带钩子路径同样加载目标行（`AfterUpdate` 观察加载模型）。
- **标识符 panic 边界（ADR-052）**：模型/选项标识符已在 `orm.New` 构造期白名单校验；`qIdent`/`joinQuotedCols` 的 panic 仅属绕过构造校验的不可达程序员错误边界，不改为运行时错误。
- 测试：`orm/version_patch_test.go`、`orm/version_integration_test.go`（真实 PostgreSQL 并发/回滚/软删除/租户/UUID 组合）。

### 5.10 CRUD 生成器字段规格、外键与 BelongsTo 关联（v1.7.19，ADR-056/057）

- `rise make:crud <Name> --field "name:type[:size][:min=N][:default=V][:unique][:ref=table.col][:belongs=Struct][:ondelete=action][:onupdate=action]"`（可重复或逗号分隔）；类型：`string/text/int/bigint/bool/decimal/uuid/time/jsonb`。
  - `decimal`：Go `decimal.Decimal`，迁移 `t.Decimal(col, precision, scale)`；可写 `amount:decimal[:precision[:scale]]`（默认 `20,2`，precision 1..1000、scale 0..precision），校验 `required`/`omitempty`；合法样本 `decimal.RequireFromString("12.34")`。
  - `uuid`：Go `string` + `t.UUID(col)`，校验 `required,uuid`/`omitempty,uuid`；合法样本标准 UUID 字符串。
  - `time`：Go `time.Time` + `t.TimestampTZ(col)`，校验 `required`/`omitempty`；合法样本 `time.Date(...)`。
  - `jsonb`：Go `map[string]any` + `t.JSONB(col)`，校验 `required`/`omitempty`；合法样本 `map[string]any{"key":"value"}`。
  - `min=` 仅支持 `string/text`；数字长度/精度参数仅 `string`（长度）与 `decimal`（precision/scale）。
- 外键与 BelongsTo（ADR-057）：
  - `ref=table.column`：仅 `int/bigint/uuid/string` 字段允许声明；迁移生成 `t.ForeignKey("col", "table", "column")`，可选 `ondelete=`/`onupdate=`（`cascade/restrict/set_null/set_default/no_action`，生成对应动作链）。
  - `belongs=Struct`（必须同时声明 `ref`）：模型追加关系字段 `Struct *Struct \`db:"-" json:"-"\``；生成 Service 注入 `orm.WithBelongsTo[model.<Name>, model.<Struct>]("<Struct>", "<FKField>", "<refColumn>", orm.New[model.<Struct>](db))`。示例：

```text
rise make:crud Order --field "title:string:64,user_id:bigint:ref=user.id:belongs=User:ondelete=cascade"
```

  - 约束：`belongs` 目标模型须已生成在同一 `app/<moduleDir>/model` 包；生成 Controller 响应 DTO 仍只含本表字段，关联加载由服务/调用方显式 `Preload`/`WithAutoPreload` 控制；`HasMany`/`HasOne`/`ManyToMany` 及 UUID 主键目标模型仍需手工声明/选项。
  - 外键字段校验：`int/bigint` 声明 `ref` 且未设 `default` 时 Create 校验 `required`、有默认值则 `omitempty`；Update 为 `omitempty`；样本合法 `1`/非法 `0`。
- 生成表始终带软删除列（`deleted_at`）。`:unique` 不再生成列级 `UNIQUE`，而是在 `SoftDeletesTZ()` 后生成 `t.UniqueIndex("col").Where("deleted_at IS NULL")`；手工模型配方相同：

```text
t.String("username", 32)
t.UniqueIndex("username").Where("deleted_at IS NULL")
```

  这样软删除记录不占用唯一值，活跃行仍受唯一约束；已有项目需重新生成 CRUD/迁移或手工应用该配方（ADR-056）。
- 模板按字段需要引入 `github.com/shopspring/decimal` / `time` import；未使用新类型/外键/关联时生成物保持原有代码形态。

---

## 6. 分页（已定）

```text
page, err := repo.Query(ctx).Where("status", 1).Paginate(ctx, page, 15)
// page.Items / Total / Page / PerPage / LastPage()
```

- `Paginate` 执行 count + data 两条 SQL，不保证同一快照强一致，文档声明。
- `Paginate` 的 `perPage` 与 `CursorPaginate` 的 `limit` 限定 1..100（v1.7.9），超限返回 `invalid_argument`；脚手架生成 Controller 将 HTTP `per_page` clamp 到 1..100。
- `CursorPaginate` 与 `Paginate` 均执行统一预加载/关系加载计划（ADR-046）：`CursorPaginate` 先裁剪到 `limit` 并编码 `NextCursor`，再对最终返回项执行关系与命名预加载器（探测行不参与加载，加载器修改不回写游标）；空结果/无行同样先校验名称。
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
9. 事务后钩子（ADR-003/050）：`tx.OnCommit(func())`；事件侧 `bus.DispatchAfterCommit(ctx, tx, event)` 显式传 tx，**删除**「检测 ctx 无事务自动派发」语义。OnCommit 为进程内尽力交付；有界队列满默认降级独立 goroutine（不丢弃、不阻塞提交），`database.WithOnCommitOverflow(database.OnCommitOverflowSync)` 可显式同步降级，`WithOnCommitFailureHandler` + `Tx.OnCommitError` 观测失败；事件 `event.WithErrorHandler` 观测异步监听失败；关键持久事件 MUST 使用 `queue.DispatchTx`（ADR-042/050）。
10. 队列事务性投递（v1.4.0 D，ADR-018）：`queue.DispatchTx(ctx, tx, job, opts...)` 在业务事务内直插 `rise_jobs`——任务与业务写同事务原子提交（Transactional Outbox，PostgreSQL）；幂等消费责任边界见 `docs/queue-contract.md`。

---

## 8. Schema 与 Migration（已定）

> PostgreSQL 高级能力（COPY / LISTEN / NOTIFY / 全文检索 / pgvector）不扩大核心 `database.Executor` API；边界、连接池/迁移约束与可复制配方见 [docs/pg-advanced.md](pg-advanced.md)（ADR-051）。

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

Schema Builder 扩展（v1.7.18，ADR-044）：

- 表级索引：`t.Index(cols...).Unique().Name(name).Where(predicate)`、`t.UniqueIndex(cols...)` 支持复合/唯一/部分索引（如 `deleted_at IS NULL` 部分唯一索引）。默认索引名取表基名（忽略 `schema.` 限定）生成 `idx_<table>_<cols...>`，超过 PostgreSQL 63 字节上限时截断并附加 `_<8位hex>` SHA-256 后缀；显式 `.Name()` 原样使用。
- 外键：`t.ForeignKey(col, refTable, refCol)` / `t.ForeignKeys(cols, refTable, refCols)` 链式 `.Name()`、`.OnDelete("CASCADE")`、`.OnUpdate(...)`；动作白名单 `CASCADE/RESTRICT/SET NULL/SET DEFAULT/NO ACTION`。
- CHECK：`t.Check(expr)`、`t.CheckNamed(name, expr)`。
- 注释：`t.Comment(text)`、`column.Comment(text)` 生成 `COMMENT ON TABLE/COLUMN` 并于建表后追加。
- 表达式拒绝 `;`、`--`、`/* */` 与控制字符；注释字符串单引号转义；标识符走 `database.QuoteIdent`。
- `Index`/`ForeignKey` 链式方法须在 `Create` 回调内调用，构建在回调返回后统一完成。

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
- OnCommit 执行器（v1.7.9）：`database.New` 默认启用有界执行器（Workers=2、Queue=256，可用 `WithOnCommitConfig` 覆盖）；R-07/ADR-042 起队列满降级为独立 goroutine 执行并记 Warn（不丢弃、不阻塞提交路径，`WaitOnCommit`/`DB.Close` 仍等待），ADR-050 新增 `WithOnCommitOverflow`（显式 Sync 同步降级）、`WithOnCommitFailureHandler`/`Tx.OnCommitError` 失败观测与 `event.WithErrorHandler`；`DB.Close` 默认 5s 宽限排空；仍为进程内尽力交付，关键持久事件使用 `queue.DispatchTx`。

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



### 5.12 v1.7.19 复核整改补充（ADR-054）

- `Value()` 普通查询保留调用方 `OrderBy`（取最新行）；仅 `DISTINCT/DISTINCT ON` 时清空排序以符合 PostgreSQL 选列约束。
- `orm.Builder.First()` 在克隆 Builder 上清分页并 `Limit(1)`；`Paginate()` 在克隆 Builder 上分页，终结方法不再污染接收者。
- `UpdateByIDs`/`DeleteByIDs` 无钩子 raw 路径按参数预算与 5000 ID 上限去重分块；带钩子路径保持既有逐行/部分成功语义，非事务下部分失败会部分生效（需原子性请在 `DB.Transaction` 内调用）。
- `database.wrapDBMessage` / `queue.wrapDB` 对 `context.Canceled` 统一返回 `*errs.Error`（`client_closed`，499，保留 cause）；`Insert`/`InsertGetID` 空数据返回 `invalid_argument`；`InsertAll` 返回真实 `RowsAffected`。
- B-14 复核结论：**维持**“仅 `ScopeWhere` 的 Update/Delete/Increment 仍 panic（作用域条件不替代显式业务写条件）”的冻结契约（see §5.8 与 `docs/security-checklist.md`）；Insert/InsertGetID/InsertAll 携带 ScopeWhere 返回 `invalid_argument`，Upsert 的 ScopeWhere 列须同时进入 data 与 conflictCols 且值匹配（N-02/ADR-055）。
- OnCommit 新增可选 `WithOnCommitOverflowLimit(n)`（默认不限制；超限时溢出回调内联执行不新增 goroutine）。
- 关联加载预解析父键字段索引（空父集仍不校验父字段）；`Create`/`Save` 复用单一 `now`；Patch 对 nil `*Optional[T]` 返回 `invalid_argument`。
