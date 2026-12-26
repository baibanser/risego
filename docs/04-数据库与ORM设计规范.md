# 文档 04：RiseGo Framework 数据库与 ORM 设计规范

> 现行设计规范 · 总纲 §8 展开 + SQL 生成规则 + 迁移策略 · ADR-002/004/005 落地

---

## 0. 文档信息

| 项 | 内容 |
| --- | --- |
| 文档编号 | 04 |
| 版本 | 2.1.6（现行，随框架版本更新） |
| 状态 | 现行（持续维护，M0 初稿已作废） |
| 上游依据 | 总纲 §8、附录 B；D05/D07/D10/D18/D19/D20；ADR-002/004/005 |
| 关联文档 | 03（Executor 与 Service 契约）、06（`errs` 错误哨兵） |

---

## 0.1 默认路径总表（R5，唯一默认入口，ADR-064）

| 场景 | 默认入口 | 备选（仅在条件满足时） |
| --- | --- | --- |
| 业务模型查询/列表 | ORM `Find`、`repo.Query(...).Get/First/Paginate` | 跨表/报告/原生 SQL 用 QueryBuilder；需要类型化结果用 `database.QueryAs[T]`/`Scan[T]` |
| PUT 完整更新 | `UpdateFields`（生成 CRUD 同款） | 整模型全列保存用 `Save`；白名单过滤后的动态 map 用 `UpdateByID`（版本化仓储需带 `version`） |
| PATCH 局部更新/显式 NULL | `orm.Optional[T]` + `orm.PatchOf[T]` + `UpdatePatch` | 快照差异列用 `UpdateChanged`；后台批量用 `UpdateByIDs` |
| 声明式关联 | `WithBelongsTo`/`WithHasOne`/`WithHasMany`/`WithManyToMany` + 显式 `Preload` | 命名加载器 `WithPreloader`/`Builder.With`；`Load*`/`Load*Str` 仅非声明式临时加载 |
| 队列投递 | 关键持久事件：与业务写同事务 `DispatchTx`；普通非关键任务：`DispatchDB` | 自定义后端才用 `Dispatch` |
| 缓存/会话 | HTTP 请求内 `ctx.Session()`；缓存默认 helper（`cache.Remember` 等） | 非 HTTP/自定义流程才用 `session.Load`；需要锁/CAS 等接口能力时直用 `cache.Store` |

写入选型细则见 §5.9（矩阵保留，但默认入口以本表为准）；关联细则见 §5.7；`make:resource`（`make:crud` 兼容别名）生成物遵循本表。
显式增量便利入口（V2.0/ADR-077，不替代本表默认路径）：`Builder.Value/Column/Chunk/OnlyTrashed/Scope`、`Repository.ForceDelete` 与 `type Scope[T]`；仅显式调用，不改变普通 CRUD/分页/软删默认行为（详见 §5.10）。`Field` 是 SQL 选列、`Column` 是提取单列结果（`Value/Column` 不能与显式 `Field` 混用）；`database.QueryBuilder.ScopeWhereCompare` 是受保护条件原语，位于用户条件括号之外，`WhereOr` 无法绕过。读取范围：**默认严格**（ADR-058/ADR-064/ADR-086）——顶层读查询未声明 `Limit/Page/NoLimit` 在构建期返回 `invalid_argument`，不执行 SQL；显式无限制用 `NoLimit()`；`Limit(0)`/非法分页继续报错。1.x 兼容逃生口 `database.WithoutRequireQueryLimit()` / `(*QueryBuilder).WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 仅恢复旧 `LIMIT 0` 安全空集（不是无限读取），嵌入子查询/CTE/UNION 分支不放宽；`WithRequireQueryLimit`/`RequireQueryLimit` 保留为显式要求严格（覆盖逃生口）。

---

## 0.2 易混 API 辨析：`orm.Optional[T]`（PATCH 字段三态） vs `Builder.Value`（单列取值）

盲测复盘（T06 首轮失败）与评审均显示，AI 容易把 `orm.Optional[T]` 当成“取单列值的 Builder 方法”或调用不存在的 `.Value` 字段。二者定位完全不同：

- **`orm.Optional[T]`**：用于 PATCH 请求 DTO 字段，区分「JSON 未传键 / 显式 `null` / 传了具体值」三态；用 `.Get()` 取值与是否有效（`func (Optional[T]) Get() (T, bool)`），或用 `.IsSet()` / `.IsNull()` 判断；交给仓储时用 `orm.PatchOf[Model](&dto)` 包装后传给 `UpdatePatch`。
- **`(*orm.Builder[T]).Value(ctx, col)` / `(*database.QueryBuilder).Value(ctx, col)`**：终结查询，只读取一行中某一列的标量值，返回 `(any, error)`（框架内部自动 `Field(col)` + `Limit(1)`，与严格查询范围兼容；返回的 `any` 需调用方自行类型断言，不要对 `Optional` 误写 `.Value`）。

```go
package ormcompare

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type Account struct {
	orm.Model
	Nickname string `db:"nickname"`
}

func (Account) TableName() string { return "account" }

type AccountPatch struct {
	Nickname orm.Optional[string] `db:"nickname"`
}

func UseOptionalVsValue(ctx context.Context, db *database.DB) error {
	repo := orm.New[Account](db)

	// 1) orm.Optional[T]：PATCH 三态 + .Get() 读取值。
	in := AccountPatch{Nickname: orm.Some("new-name")}
	if val, ok := in.Nickname.Get(); ok {
		_ = val // 仅在字段被设置且非 null 时写入
	}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[Account](&in)); err != nil {
		return err
	}

	// 2) Builder.Value：查询单行单列标量（内部自动 Limit(1)），结果是 any。
	v, err := repo.Query(ctx).Where("id", 1).Value(ctx, "nickname")
	if err != nil {
		return err
	}
	name, _ := v.(string)
	_ = name
	return nil
}
```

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
	Profile  map[string]any  `db:"profile"  json:"profile"`
}

func (User) TableName() string { return "user" }
```

1. 表名默认 snake_case **单数**（D20，与 TP5.1 一致，源码已核实 `Loader::parseName` 不变形）；`TableName()` 可覆盖。
2. 金额仅 `decimal.Decimal`；ORM 模型任意 `float32/float64` 字段构造期报错（D18）；`schema.Column.Default` 同样拒绝 `float32/float64`（schema 仅有 `Decimal` 数值列，无 Float/Double；统一 float 策略见 ADR-065）。
3. 时间 `time.Time` + `timestamptz` + UTC（D19）；禁止字符串存时间；写入自动时间戳统一 UTC，读映射保持驱动返回值、不做隐式时区转换（ADR-065）。
4. 主键默认 int64 自增；UUID 需显式 `orm.WithUUIDPK[T]()`。
5. 软删除：`DeletedAt IS NULL` 自动追加到受保护 scope 层（`WhereOr`/`WhereOrGroup`/`Scope` 无法绕过）；`Unscoped()` 只移除软删除条件并保留租户等其它 scope；`OnlyTrashed()` 替换为受保护的 `IS NOT NULL`。
6. 时间戳在 Create/Update 路径自动维护；批量 Update 也 MUST 更新 `updated_at`；软删除（`Delete`/`DeleteByIDs`）与 `Restore` 同样刷新 `updated_at`（模型存在时间戳列时，ADR-100）。
7. JSONB 使用 `map[string]any`（与生成器及 §5.x 示例一致）；`.JSONPath()` 查询扩展 P1。
8. v1.7.7：`UpdateByID`/`UpdateByIDs` 拒绝主键、软删除与自动维护时间戳列并固定 SET 列顺序；模型缺少默认时间戳/软删除字段时关闭对应能力（不生成不存在的列条件），显式列覆盖选项缺少对应字段时构造期报错。

### 2.1 时间戳/软删除列名（ADR-004/ADR-070，已定）

- 默认列名：`created_at` / `updated_at` / `deleted_at`（Laravel 风格）；默认行为不变，Starter/配置不提供全局列名开关。
- TP5.1 默认是 `create_time` / `update_time` / `delete_time`（源码 `TimeStamp.php:31,37`、`SoftDelete.php:213` 已核实）。`orm.WithTimestampColumns` / `orm.WithDeletedAtColumn` 与显式预设 `orm.WithTP51Timestamps[T]()`（等价于同时设置 `create_time`/`update_time`/`delete_time` 三个覆盖列名）是**每个 `orm.New` 单独传入的 `RepositoryOption`**（无全局配置）；模型仍嵌入 `orm.Model`，仅 DB 列名映射改变；事务内重绑仓储推荐用 `repo.WithExecutor(tx)` 自动继承全部 `RepositoryOption`（不必重复抄写选项，ADR-096），子仓储未显式指定列名时在 Preload 中自动继承父仓储的非默认列名（子显式指定的列优先）；`WithTP51Timestamps` 与 `WithTimestampColumns`/`WithDeletedAtColumn` 在同一个 `orm.New` 混用会在构造期 panic（明确列出冲突选项），重复传入同一预设幂等。Schema 迁移可使用 `schema.TP51TimestampsTZ(t)`（`create_time`/`update_time` 为 `TIMESTAMPTZ NOT NULL DEFAULT now()`，`delete_time` 可空），也可继续使用 `t.TimestampTZNow("create_time")` / `t.TimestampTZ("delete_time").Nullable()` 等显式列名（不要使用 `Default("now()")`，普通字符串会被加引号）。默认列名与 `TimestampsTZ`/`SoftDeletesTZ` 行为不变；TP 预设仅在迁移场景显式使用，Starter/Skills 默认仍推荐 `created_at`/`updated_at`/`deleted_at`。

```go
package tpdoc

import (
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/schema"
)

type LegacyOrder struct{ orm.Model }

func (LegacyOrder) TableName() string { return "legacy_order" }

// 每个 orm.New（含事务内 repo 与子仓储）显式传入预设；无全局配置；重复传入幂等。
func NewLegacyRepo(db *database.DB) *orm.Repository[LegacyOrder] {
	return orm.New[LegacyOrder](db, orm.WithTP51Timestamps[LegacyOrder]())
}

// 等价的显式选项写法（不可与 WithTP51Timestamps 在同一个 orm.New 中混用）。
func NewLegacyRepoExplicit(db *database.DB) *orm.Repository[LegacyOrder] {
	return orm.New[LegacyOrder](db,
		orm.WithTimestampColumns[LegacyOrder]("create_time", "update_time"),
		orm.WithDeletedAtColumn[LegacyOrder]("delete_time"),
	)
}

// 迁移定义使用 TP5.1 预设（等价于下方显式 TimestampTZNow/TimestampTZ 列）。
func CreateLegacyOrder(b *schema.Builder) {
	b.Create("legacy_order", func(t *schema.Table) {
		t.BigIncrements("id")
		schema.TP51TimestampsTZ(t)
	})
}

// 等价显式列定义（自定义列名或需要逐列控制时）。
func CreateLegacyOrderExplicit(b *schema.Builder) {
	b.Create("legacy_order_explicit", func(t *schema.Table) {
		t.BigIncrements("id")
		t.TimestampTZNow("create_time")
		t.TimestampTZNow("update_time")
		t.TimestampTZ("delete_time").Nullable()
	})
}
```

差异 MUST 写入《TP → RiseGo 迁移对照表》；`Column.Default("now()"/"gen_random_uuid()")` 当前会按字符串加引号（见 `docs/db-dialects.md`），函数默认值用 `TimestampTZNow`/`TimestampsTZ` 或 `Raw`。

---

## 3. 元数据与反射边界（D06，已定）

1. 表名/字段映射/主键/时间戳列**首次使用时**反射解析，结果入 `sync.Map` 缓存，后续零反射。
2. 元数据按模型类型由 `parseMeta` 首次使用时反射解析并缓存（`sync.Map`），当前不提供手动注册元数据的 API；`rise make:model` 可生成 `TableName()` 覆盖默认表名。
3. 反射仅限结构体 → 列映射；MUST NOT 用于依赖注入、方法名派发、路由扫描。
4. 模型类型参数 `T` MUST 为结构体值类型；`orm.New[*T]` 等指针模型类型在构造期报错并提示使用 `orm.New[T]`（R-02）。
5. 驱动值映射：有符号整型字段（`int/int8/int16/int32/int64`）接受驱动有符号整数及安全范围内无符号整数，按目标位宽检查溢出；无符号整型字段拒绝负值并检查位宽；字符串到整型仍拒绝，float 字段在构造期拒绝（D18）。PostgreSQL `SMALLINT`（`int2` → `int16`）据此映射到 Go `int` 等字段（R-01）。PostgreSQL 数组（`TEXT[]`/`INTEGER[]` 等经 pgx 解码为 `[]any`）映射到 Go 切片（如 `[]string`/`[]int32`/`[]int64`）时逐元素转换并检查类型/溢出；任一元素失败整体返回转换错误且不部分写入；`[]byte` 保持既有字节语义。`UUID` → `string`（标准带连字符格式）、`JSONB` ↔ `map[string]any`（JSON 数字解码为 `float64`）、enum → `string`、`NUMERIC(38,18)` → `string`（保留完整精度）/`decimal.Decimal`/`pgtype.Numeric`、NULL → `nil`/可空指针/零值；`DATE`/`TIMESTAMPTZ` 保留 UTC 时刻与微秒精度（ADR-088，PostgreSQL 18 集成验证）。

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
| 复合查询 | `Union(other)` / `UnionAll(other)` 返回 `CompoundQuery`（`OrderBy`/`Limit`/`Page`/`NoLimit`/`Build`/`SQL`/`Query`/`Get`） | 分支冻结并括号包裹；分支需显式行数范围；顶层默认严格（缺失范围构建期报错）；仅首分支显式 `WithoutRequireQueryLimit` 时顶层恢复 `LIMIT 0`；分支不受逃生口放宽（ADR-045/058/086）；不接受行锁；执行配置取首个分支 | 已定 |
| 窗口 | `WindowFunc` 枚举 + `NewWindow(fn, col)`（`.Offset/.PartitionBy/.OrderBy/.As/.RowsBetween/.RangeBetween`）+ `SelectWindow(expr)` | 仅允许 SELECT 列表；函数白名单；别名必填；列/偏移校验；`ROWS/RANGE BETWEEN` 固定 frame 边界校验（起终点顺序、非负偏移；RANGE 带偏移要求恰一个 ORDER BY）；`Count`/聚合遇窗口或 CTE 返回 `invalid_argument`（ADR-045/ADR-047） | 已定 |
| 分组/锁 | `Distinct(cols...)` / `GroupBy(cols...)` / `Having(col, val)` / `HavingRaw(sql, args...)` / `ForUpdate()` / `ForShare()` | `Distinct(cols...)` 生成 `DISTINCT ON`；`Having` 支持比较/NULL，聚合表达式用 `HavingRaw`；行锁须在事务内使用（ADR-043）；非事务 `db.Table(...)` 执行 `ForUpdate`/`ForShare` 构建/执行期返回 `invalid_argument`（ADR-094） | 已定 |
| 连接 | `Join` / `LeftJoin` / `RightJoin` | 表名列名走标识符校验（表名最多 `schema.table` 两段，列名允许限定；ADR-100） | 已定 |
| 聚合 | `Count` / `Sum` / `Avg` / `Max` / `Min` | 返回 `(T, error)`，空集返回 0 | 已定 |
| 排序 | `OrderBy(col, dir)` | 方向为枚举 `database.Asc/Desc`，禁止字符串拼接 | 已定 |
| 受保护条件 | `ScopeWhere(col, val)` / `ScopeWhereCompare(col, op, val)` / `ScopeWhereRaw(raw, args...)` | 渲染在全部用户条件括号之外（AND），`WhereOr/WhereOrGroup` 无法绕过；`ScopeWhereCompare` 仅支持 `=, <>, >, >=, <, <=`，`nil` 仅 `=`→`IS NULL`、`<>`→`IS NOT NULL`；`ScopeWhereRaw` 支持 `?` 参数绑定（空片段拒绝，复合 keyset 游标使用，ADR-100）；非法运算符/nil 组合返回 `invalid_argument`（ADR-048/077） | 已定（V2.0/ADR-077/ADR-100 增量） |
| 分页 | `Page(page, perPage)` / `Paginate` | `Paginate` 额外执行 count | 已定 |
| 写 | `Insert` / `InsertAll` / `Update` / `Delete` / `Increment` / `Decrement` / `Upsert` / `UpsertWithOptions` | `Increment` 原子；金额仍 decimal 运算；写列名（INSERT 列清单/SET/冲突与更新列/自增列）MUST 单段标识符（`a.b` 构建期 `invalid_argument`），表名最多 `schema.table` 两段；部分唯一索引用 `UpsertWithOptions(..., database.WithConflictWhere("deleted_at IS NULL"))`（ADR-100） | 已定 |
| 返回 | `Get` / `First` / `Value` / `Scan(&dst)` | `Get` 返回 `[]map[string]any`（TP 心智）；强类型用 `Scan`；主键查询 `Find` 属 `orm.Repository`（见 §5） | 已定 |
| 限制 | `Limit(n)` / `NoLimit()` | 见 §4.2（ADR-005） | 已定 |
| 逃生口 | `AllowFullTable()` | 解除写操作空条件 panic | 已定 |
| 原生 | `Raw(ctx, sql, args...)` | 仅 Repository 内部，必须参数化 | 已定 |
| 原生类型化 | `database.QueryAs[T](ctx, exec, sql, args...)` / `database.Scan[T](rows)` | 按 `db` 标签/snake_case 映射结构体切片（嵌入展平），支持标量/time/scanner/Valuer；未知列忽略，列级错误带上下文 | 已定（ADR-043） |

### 4.2 空值/边界行为（已定）

| 方法 | 边界行为 | 备注 |
| --- | --- | --- |
| `Where(col, val)` | `val == nil` → `IS NULL` | 与 TP5.1 一致（源码 `Builder.php` parseWhereItem 已核实）；变参原生条件用 `WhereRaw(sql, args...)` |
| `WhereIn(col, vals...)` | 空切片 → 恒假 `1=0` | **TP5.1 实际生成 `IN ('')`**，行为不同，迁移对照表标注 |
| `WhereBetween(col, a, b)` | `a > b` → `errs.ErrInvalid` | |
| `Limit(n)` | `n <= 0` → `errs.ErrInvalid`（ADR-005：总纲「Limit(0) 不限制」废止——与 SQL `LIMIT 0` 空集语义及 TP 行为冲突，且是防全表检查的漏洞）；设置后清除既有 `Page`/`NoLimit` 状态 | 无限制读查询用显式 `NoLimit()`；`Limit`/`Page`/`NoLimit` 混用为后调用者覆盖（ADR-058） |
| 读查询未声明 `Limit`/`Page`/`NoLimit` | **默认严格**（ADR-086）：构建期 `invalid_argument`（提示严格范围模式），不执行 SQL；仅显式兼容逃生口（`database.WithoutRequireQueryLimit()` / `(*QueryBuilder).WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()`）恢复 1.x `LIMIT 0` 安全空集 | `First`/`Value`/`Count`/`Paginate`/`CursorPaginate`/`Chunk` 与显式 `NoLimit()` 放行；逃生口不生成无 LIMIT 查询，嵌入子查询/CTE/UNION 分支不放宽；`WithRequireQueryLimit`/`RequireQueryLimit` 保留为显式要求严格（覆盖逃生口）；Starter 模板直接使用默认严格（ADR-058/064/086） |
| `Value`/`Get`/`QueryRaw` 返回类型（CORE-003） | 文本类列（VARCHAR/CHAR/TEXT 等）返回 `string`（pgx 原生），JSON/JSONB 与数值类型按 pgx 驱动值返回；ORM UUID 主键列映射为字符串 | BINARY/BYTEA 保持 `[]byte`；NULL → `nil`；未命中记录返回错误 |
| `Update/Delete` 无条件 | panic（防全表误操作；与 TP5.1 抛异常同构，TP 需显式传 `true`）；仅 `ScopeWhere` 条件视为有 WHERE | 逃生口 `AllowFullTable()` |
| 标识符段数 / 写入列键 | 表名与 Join 表最多两段（`schema.table`），列路径最多三段（`schema.table.column`）；INSERT/UPDATE SET/Upsert 冲突与更新列/Increment 列名仅允许单段（`"a.b"` 构建期 `invalid_argument`，不执行 SQL） | 与 ORM `validTableIdent`/`validColumnIdent` 对齐；避免执行期 PG 语法错误被记为 500（ADR-100） |
| 写操作携带读修饰 | `Update/Delete/Increment/Decrement/Upsert` 检测到 `Limit/Page/NoLimit/OrderBy/Join/GroupBy/Having/Distinct/Field`/行锁 → `invalid_argument` | 不再静默生成全量写 SQL；先用子查询/CTE 选出主键再写（文档 04 §4.2 fail-closed） |
| 子查询/CTE/UNION 分支未显式声明行数 | 构建期 `invalid_argument`（避免默认 `LIMIT 0` 静默空集；逃生口不放宽） | 调用 `Limit`/`Page`/`NoLimit`；顶层默认同样要求显式范围（仅显式逃生口恢复 `LIMIT 0`）（ADR-045/086） |
| 匿名/子查询行锁 | 子查询/CTE/UNION 分支含 `ForUpdate`/`ForShare` → `invalid_argument` | PostgreSQL UNION 不支持行锁；行锁仅顶层 |
| 非事务 Executor 行锁 | `db.Table(...)` 上 `ForUpdate`/`ForShare` 的 `SQL`/`Build`/`Get`/`First`/`Value`/`Count`（含 ORM 仓储）→ `invalid_argument` | 行锁须在 `Transaction` 闭包 `tx.Table(...)` / `orm.New[T](tx)` 上执行；避免语句结束隐式提交即释放锁（ADR-094） |
| `Count`/`Sum`/`Avg`/`Max`/`Min` 遇 CTE/窗口 | `invalid_argument`（不静默忽略语义） | 复合/窗口查询通过 `Get`/`QueryAs[T]` 或先落入 CTE 再统计（ADR-045） |
| 分组 `Count` / 单值聚合 | `GroupBy().Count()` 统计分组数（子查询投影固定为分组键）；`Sum/Avg/Max/Min` 遇 `GroupBy/Having/Distinct/Limit/Page/OrderBy/Field`/行锁 → `invalid_argument` | 聚合只作用于全部匹配行；分组聚合请用原始查询或 `Get/QueryAs` 自行处理（ADR-099） |
| `WhereJSONPath` 比较 | 数值类型与数字形态字符串按数值比较（仅匹配 JSON number，`jsonb_typeof` 守卫防混合类型转换报错）；bool 按布尔；其他字符串按文本 | `WhereJSONTextPath`/`OrJSONTextPath` 始终文本（字典序）；op 白名单 `= != > < >= <=`（ADR-099） |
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
	Get(ctx)                                  // []model.User（示例显式 Limit；勿省略读取范围）

created, err := repo.Create(ctx, &model.User{Username: "tom"})
err = repo.Save(ctx, u)                       // 主键为零值→插入，否则更新（文档必须写明）
err = repo.UpdateByID(ctx, 100, map[string]any{"status": 1})
err = repo.Delete(ctx, 100)
```

1. `Find` 未命中返回 `errs.ErrNotFound`，不返回零值 + nil（ADR-001）。
2. `Create` 回填自增 ID 与时间戳（`created_at`/`updated_at` 仅在零值时填充，保留显式值与 `BeforeCreate` 修改，与 `CreateAll` 一致）；带 `default:"<literal>"` 标签的字段在 Create 时若为零值则省略该列（由数据库 DEFAULT 生效，并经 `INSERT ... RETURNING` 回填模型；R-05/ADR-042）。`Save` 更新路径仍写全列（可显式清零）；`CreateAll` 仅当某 default 列在全部行均为零值时省略（混合零/非零行保留该列，不逐行回填）。
3. `Query` 返回 `*orm.Builder[T]`，条件方法与 `database` 同名同义；终结 `Get/First/Paginate`。（v1.4.0 B1：Join/WhereRaw/JSON 系/Or 系/Upsert/Increment/Decrement 透传已落地，见 ADR-017。）
4. 模型事件（P1）：`orm.Hooks[T]` 显式注册 `BeforeCreate/AfterCreate/BeforeUpdate/AfterUpdate/BeforeDelete/AfterDelete`；不靠方法名反射。`UpdateByID/UpdateByIDs` 钩子路径单次更新复用同一 `now` 写入 SQL 并回填模型 `updated_at`，`AfterUpdate` 切换前读到的值与库一致（ADR-099）。TP 模型事件对照（`before_insert` 等，源码 `ModelEvent.php`）写入迁移对照表；`Restore` 事件对随软删除恢复能力 v1.1 一并补。失败语义与覆盖矩阵见 §5.1（ADR-037）。
5. `Get` 返回 `[]T` 值切片；关联/预加载：显式 `Load*` 批量二次查询、命名预加载 `Preloader[T]`/`WithPreloader`/`Builder.With`（v1.7.15），以及声明式关系 `WithHasMany`/`WithHasOne`/`WithBelongsTo`/`WithManyToMany` + `Preload`/`WithAutoPreload`（默认关闭）与请求级 `TrackNPlusOne` 追踪器（ADR-046；详见 §5.7/§5.8）。

### 5.1 模型事件失败语义与覆盖矩阵（ADR-037 / v1.7.15 ADR-038）

| 钩子 | 时机 | 返回 error 的语义 | 注意 |
| --- | --- | --- | --- |
| `Before*` | SQL 执行前 | 中止操作并原样返回错误，SQL 不执行，后续钩子不执行 | 可用于校验/拒绝 |
| `After*` | SQL 执行后 | 原样返回错误，**不会自动回滚**已执行的写入 | 非事务调用下写入已持久化；MUST NOT 当作“未写入”直接重试；需回滚 MUST 在 `DB.Transaction` 内调用并透传错误 |

- 同一类钩子中首个返回 error 的钩子即中止后续同类钩子；钩子 panic 不做 recover，向上传播。
- 触发矩阵（v1.7.15 / ADR-039）：`Create`、`Save`（主键零值走 Create；否则走 BeforeUpdate/AfterUpdate）、`Delete`、`Restore` 触发；`CreateAll` 逐项触发 BeforeCreate/AfterCreate；`UpdateByID`/`UpdateByIDs` 仅对存在行逐行触发 BeforeUpdate/AfterUpdate（`UpdateByID` 不存在仍返回 `ErrNotFound`；BeforeUpdate 对 data 涉及列的修改回写 UPDATE，未修改的列含 nil 保留原值）；`DeleteByIDs` 仅对存在行逐行触发 BeforeDelete/AfterDelete；`Builder.Upsert`/`UpsertWithOptions` **不触发**（保持 ADR-037 契约）；Builder 批量 Update/Delete **不触发**。`UpdateByIDs`/`DeleteByIDs` 的钩子路径先按主键 `IN` 批量预取存在行再逐行写（避免 2N 次 SELECT+写往返），非事务部分写入语义不变（ADR-100）。
- 未注册任何钩子时，`CreateAll`/`UpdateByID`/`UpdateByIDs`/`DeleteByIDs` 保持原单条批量 SQL 路径（不改变性能与部分命中语义）。
- 自动回滚语义仍 MUST 由调用方显式事务 + 错误传播实现，框架不在非事务路径自动补偿。

### 5.7 关联加载、多对多与预加载（v1.7.15）

> **默认声明式写法（R5，ADR-070）**：使用 `WithHasMany`/`WithHasOne`/`WithBelongsTo`/`WithManyToMany`（租户变体 `WithTenantManyToMany`/`WithGlobalManyToMany`）注册关系，并在查询显式 `Preload("字段")`（仓储级 `WithAutoPreload` 默认关闭，仅显式开启时默认加载）。参数术语：`field`=父模型关系字段（`[]C` 或 `*C`，导出且 `db:"-"`）；`parentRefField`=父模型 Go 字段名（取值为匹配键）；`targetRefCol`=目标/子表 DB 列名；`childRepo`=目标仓储。`WithHasOne` 与 `WithBelongsTo` 查询内核相同，仅业务方向语义不同。命名预加载器 `WithPreloader`/`Builder.With` 是独立命名空间；`Load*`/`Load*Str`/`LoadManyToMany*` 仅作为高级/非声明式临时加载逃生口，不作为默认入口。

- `orm.LoadManyToMany[P,C](ctx, childRepo, parents, joinTable, joinParentCol, joinChildCol, parentField)`：中间表 IN 批量查询（500 分块）+ 子表主键 IN 批量查询，按父键分组去重；`LoadManyToManyStr` 为 string/UUID 键变体；子查询遵循 `childRepo` 软删除过滤；直接调用不包含中间表租户过滤（子仓储启用租户时缺租户仍在任何 SQL 前返回 `unauthorized`），父仓储启用租户应使用声明式 `WithTenantManyToMany`（ADR-059）。
- 命名预加载：`WithPreloader[T](name, fn Preloader[T])` 注册到 `Repository`；查询时 `repo.Query(ctx).With("name").Limit(10).Get(ctx)` / `.First(ctx)` / `.Paginate(ctx, page, perPage)` 在映射完成后按 `With` 声明顺序（重复名称只执行一次）调用 `fn(ctx, repo, parents)`；未注册名称在空结果同样返回 `invalid_argument`，全部名称先校验再执行，错误直接传播。
- `decimal.Decimal` 字段：读路径先经 `driver.Valuer`（如 pgtype.Numeric → 文本）再走 `sql.Scanner`，写路径由 decimal 的 Valuer 支持；无需额外 codec 即可读写 `NUMERIC`。
- 声明式关系（v1.7.18，ADR-046；阶段一租户加固 ADR-059）：`WithHasMany[T,C](field, parentKeyField, childFKCol, childRepo)`、`WithHasOne[T,C](field, parentFKField, relatedKeyCol, childRepo)`、`WithBelongsTo[T,C](field, parentFKField, relatedKeyCol, childRepo)`、`WithManyToMany[T,C](field, parentKeyField, joinTable, joinParentCol, joinChildCol, childRepo)`（原签名保留，父启用租户时 fail-closed）与 `WithTenantManyToMany[T,C](..., joinTenantCol, childRepo)`（中间表租户过滤）、`WithGlobalManyToMany[T,C](...)`（显式全局中间表）在 `New` 构造期校验并保存字段索引/加载闭包（不进入 `metaCache`）；关系字段必须导出且带 `db:"-"`，HasMany/M2M 类型精确为 `[]C`、HasOne/BelongsTo 为 `*C`；父键仅支持有符号整数或 string；子列/中间表/重复字段非法在构造期 panic（`invalid_argument`）。父仓储启用租户时子仓储必须启用租户列或显式 `WithTenantExempt[T]()`，ManyToMany 必须声明中间表租户列或全局例外，否则构造期 fail-closed。
- 自动/显式预加载：`WithAutoPreload[T]()` 开启仓储默认自动加载（默认关闭）；`Builder.Preload(fields...)` 显式选择、`WithAutoPreload()`/`WithoutAutoPreload()` 覆盖仓储默认。`Get`/`First`/`Paginate`/`CursorPaginate` 统一加载计划：自动关系（声明序）→ 显式 `Preload`（调用序去重）→ `With` 命名预加载器；全部名称先校验（未声明/未注册返回 `invalid_argument`），空结果只校验不执行；`First` 无行先校验名称再返回 `ErrNotFound`。
- 加载执行：关系加载复用现有 `Load*`（string/UUID 键走 `*Str`），加载时把子仓储执行器重绑到父 `Repository.exec`（同一 tx/DB），并禁用子仓储自动关系/已声明关系（仅加载直接关系一层，避免递归）；HasMany/M2M 无匹配字段为空非 nil 切片，HasOne/BelongsTo 无匹配为 nil。加载错误直接返回；已执行加载器的内存修改不回滚。
- 投影与事务约束：使用 `Field`/`Distinct`/`GroupBy`/`Having`/`HavingRaw`/`Join` 等自定义投影同时请求关系加载时返回 `invalid_argument`（防止父键未选中/非完整模型）；`Count`/Upsert/写操作不加载关系；事务内关系查询继承父执行器。
- 查询预算（RG20-032/ADR-088 已实测）：父查询 1 条；HasMany/HasOne/BelongsTo 各 1 条批量 `IN` 查询；ManyToMany 为 2 条（中间表 `IN` + 子表主键 `IN`），与父行数无关——HasMany+HasOne+ManyToMany 合计 5 条、BelongsTo 2 条；`TrackNPlusOne` 报告各分组 `Executions=1`、`Suspicious=false`。`Field` + 关系 `Preload` 返回 `invalid_argument`（无关系加载的字段投影正常）；`LoadHasMany` 等 `Load*` 降级路径同样为 1 条批量查询。集成测试见 `orm/relation_budget_integration_test.go`，租户隔离见 `TestTenantRelationIsolationPostgreSQL`/`TestTenantRelationConstructionFailClosed`（缺失/非法租户在任何 SQL 前 fail-closed）。
- N+1 观测（`orm/nplusone.go`）：`TrackNPlusOne(ctx, opts...)` 写入请求级 tracker；`Report()` 返回 `QueryCount` 与按表+归一化 SQL 形态聚合的 `Groups`（`Fingerprint` 不含参数值，`MaxArgs`、`Executions`、`Suspicious`），默认阈值 5、最大参数数 2、最多 256 个指纹组；只采集 `Repository.queryRows` 读路径（Get/First/Paginate/Cursor/Find/Load*/预加载），不采集写操作、`Count` 与原生 `DB.Query/Raw`；只报告不阻断、线程安全。
- 键边界修复：`keyAt` 无符号整数安全转换/溢出返回 `invalid_argument`；所有 `Load*` 及声明式关系统一跳过零值父键（不发 SQL）；子外键列缺失在加载校验阶段（含空父集合）报错。

#### 四类关系最小示例（可编译）

```go
package ormrel

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type User struct {
	orm.Model
	Posts   []Post   `db:"-"`
	Profile *Profile `db:"-"`
	Tags    []Tag    `db:"-"`
}

func (User) TableName() string { return "user" }

type Post struct {
	orm.Model
	UserID int64 `db:"user_id"`
	User   *User `db:"-"`
}

func (Post) TableName() string { return "post" }

type Profile struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Bio    string `db:"bio"`
}

func (Profile) TableName() string { return "profile" }

type Tag struct {
	orm.Model
	Name string `db:"name"`
}

func (Tag) TableName() string { return "tag" }

func BuildRelationRepos(db *database.DB) (*orm.Repository[User], *orm.Repository[Post]) {
	postRepo := orm.New[Post](db)
	profileRepo := orm.New[Profile](db)
	tagRepo := orm.New[Tag](db)
	userRepo := orm.New[User](db,
		orm.WithHasMany[User, Post]("Posts", "ID", "user_id", postRepo),
		orm.WithHasOne[User, Profile]("Profile", "ID", "user_id", profileRepo),
		orm.WithManyToMany[User, Tag]("Tags", "ID", "user_tag", "user_id", "tag_id", tagRepo),
	)
	postWithUser := orm.New[Post](db,
		orm.WithBelongsTo[Post, User]("User", "UserID", "id", userRepo),
	)
	return userRepo, postWithUser
}

func LoadRelationExamples(ctx context.Context, userRepo *orm.Repository[User], postRepo *orm.Repository[Post]) error {
	users, err := userRepo.Query(ctx).Preload("Posts", "Profile", "Tags").NoLimit().Get(ctx)
	if err != nil {
		return err
	}
	posts, err := postRepo.Query(ctx).Preload("User").NoLimit().Get(ctx)
	if err != nil {
		return err
	}
	_, _ = users, posts
	return nil
}
```

- 关系字段必须导出且带 `db:"-"`；HasMany/ManyToMany 类型精确为 `[]C`，HasOne/BelongsTo 为 `*C`；HasOne 的“一对一”由子表唯一约束保证，ORM 仅取首条。
- 加载入口：显式查询使用 `Builder.Preload("关系字段")`；仓储级默认开启使用 `WithAutoPreload[T]()` 并用 `WithAutoPreload()/WithoutAutoPreload()` 覆盖。批量关系加载是 `IN` 查询，不会产生 N+1。
- 租户场景：父仓储启用 `WithTenantColumn` 时，子仓储必须启用租户列或显式 `WithTenantExempt`；多对多必须改用 `WithTenantManyToMany(..., joinTenantCol, childRepo)` 或显式 `WithGlobalManyToMany(...)`，不能直接用旧 `WithManyToMany`（构造期 fail-closed，ADR-059）。

### 5.8 多租户行级自动隔离（v1.7.18，ADR-048）

启用方式：仓储构造时显式声明租户列（列对应字段须为 `string` 或 `tenant.ID`，构造期校验；主键/软删除/时间戳列不可作为租户列）：

```go
package ormtenant

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type Parent struct {
	orm.Model
	TenantID string       `db:"tenant_id"`
	Name     string       `db:"name"`
	Children []Child      `db:"-"`
	Tags     []Tag        `db:"-"`
	Dict     *GlobalDict  `db:"-"`
}

func (Parent) TableName() string { return "doc_tenant_parent" }

type Child struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	ParentID int64  `db:"parent_id"`
	Name     string `db:"name"`
}

func (Child) TableName() string { return "doc_tenant_child" }

type Tag struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Name     string `db:"name"`
}

func (Tag) TableName() string { return "doc_tenant_tag" }

// GlobalDict 是显式声明的跨租户全局字典表（无 tenant_id 列）。
type GlobalDict struct {
	orm.Model
	Code string `db:"code"`
}

func (GlobalDict) TableName() string { return "doc_global_dict" }

func BuildTenantRepos(db *database.DB) {
	childRepo := orm.New[Child](db, orm.WithTenantColumn[Child]("tenant_id"))
	tagRepo := orm.New[Tag](db, orm.WithTenantColumn[Tag]("tenant_id"))
	dictRepo := orm.New[GlobalDict](db, orm.WithTenantExempt[GlobalDict]())

	// 父仓储启用租户时，子仓储必须显式启用租户或声明 WithTenantExempt；
	// ManyToMany 必须声明中间表租户列（WithTenantManyToMany）或全局例外（WithGlobalManyToMany）。
	_ = orm.New[Parent](db,
		orm.WithTenantColumn[Parent]("tenant_id"),
		orm.WithHasMany[Parent, Child]("Children", "ID", "parent_id", childRepo),
		orm.WithHasOne[Parent, GlobalDict]("Dict", "ID", "id", dictRepo),
		orm.WithTenantManyToMany[Parent, Tag]("Tags", "ID", "doc_tenant_parent_tag", "parent_id", "tag_id", "tenant_id", tagRepo),
	)
	_ = orm.New[Parent](db,
		orm.WithTenantColumn[Parent]("tenant_id"),
		orm.WithGlobalManyToMany[Parent, Tag]("Tags", "ID", "doc_tenant_parent_tag_global", "parent_id", "tag_id", tagRepo),
	)
	// 默认严格范围（ADR-086）：未声明 Limit/Page/NoLimit 的读查询构建期返回 invalid_argument。
	// DB 显式启用兼容逃生口时，可在仓储上 WithRequireQueryLimit 强制严格。
	_ = orm.New[Parent](db,
		orm.WithTenantColumn[Parent]("tenant_id"),
		orm.WithRequireQueryLimit[Parent](),
	)
}

func QueryWithTenantAndLimit(ctx context.Context, repo *orm.Repository[Parent]) ([]Parent, error) {
	ctx = tenant.WithID(ctx, "tenant-a")
	return repo.Query(ctx).Where("name", "demo").Limit(100).Get(ctx)
}
```

- fail-closed：租户仓储所有读写路径先 `tenant.Require(ctx)`；缺失/非法租户返回 `unauthorized`（401）且不执行 SQL，不回退默认租户；构造查询 ctx 与终结调用 ctx 租户不一致返回 `invalid_argument`。
- 读隔离：`Repository.Query(ctx)` 自动注入主表租户 `ScopeWhere`，条件包裹在全部用户条件之外以 AND 渲染，`WhereOr`/`WhereOrGroup` 无法绕过；`Unscoped()` 只移除软删除过滤，不移除租户条件；`Find`/`Count`/`Paginate`/`CursorPaginate`/聚合与关联子查询全部继承。
- 写隔离：`Create`/`CreateAll` 自动填充零值租户字段并写入模型（Before/AfterCreate 钩子可见，钩子篡改租户返回 `forbidden`；显式非空不一致返回 `forbidden` 403）；`Save` 从 SET 排除租户列并追加租户 WHERE；`UpdateByID(s)` 禁止更新租户列并追加租户条件（跨租户 0 行 → `ErrNotFound`）；`Delete`/`DeleteByIDs`/`Restore` 追加租户条件；`Upsert` 要求 `conflictCols` 包含租户列、`updateCols` 不含租户列、数据租户一致/自动填充；`Increment`/`Decrement` 禁止租户列。
- 关联加载（ADR-059）：`Load*`/命名预加载使用子仓储自身的租户配置，子仓储缺失租户同样失败关闭；声明式关系在父仓储启用租户时构造期要求子仓储启用租户或显式 `WithTenantExempt`；ManyToMany 使用 `WithTenantManyToMany` 时中间表查询追加租户列参数化条件，`WithGlobalManyToMany` 显式声明全局中间表，旧 `WithManyToMany` 在父启用租户时构造期 fail-closed；缺租户在任何 SQL 前返回 `unauthorized`；事务内重绑父执行器时保留租户绑定；`WithPreloader` 回调内部查询由调用方负责租户边界。
- Join 边界：主表自动隔离；`Join`/`LeftJoin`/`RightJoin` 不猜测被连接表列名，须用 `Builder.ScopeWhere("别名/表.tenant_id", tenantID)` 或 `database.QueryBuilder.ScopeWhere` 给连接表加受保护条件。
- 数据层：`(*database.QueryBuilder).ScopeWhere(col, val)` 提供通用受保护 AND 条件；`Clone` 深拷贝作用域条件；写操作空条件 panic 契约保持不变（作用域条件不替代显式业务条件）。无 WHERE 的 `Insert`/`InsertGetID`/`InsertAll` 携带 `ScopeWhere` 返回 `invalid_argument`；`Upsert` 要求每个 `ScopeWhere` 列同时出现在 `data` 与 `conflictCols` 且值匹配（否则 `invalid_argument`，防止冲突键绕过作用域；N-02/ADR-055）。
- 跨层边界：缓存/队列/幂等键通过 `tenant.Scope(tid, parts...)`（`idempotency.WithScope`）与 `tenant.UniqueKey(tid, key)` 做租户命名空间；框架不对任意 key 隐式改写；原生 `DB.Query/Raw/Exec` 与中间表关联须调用方显式保证租户条件；后台任务/CLI 使用租户仓储时须在任务 ctx 携带租户。

### 5.9 ORM 变更列、乐观锁与类型化写路径（v1.7.18，ADR-049）

默认入口以 §0.1《默认路径总表（R5）》为准；下表为细粒度写入矩阵与高级路径细则。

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
| 插入或冲突更新 | `Builder.Upsert(ctx,data,conflictCols,updateCols)` / `Builder.UpsertWithOptions(..., database.WithConflictWhere(...))` | 不触发 | 拒绝（`invalid_argument`） | 租户仓储要求 `conflictCols` 含租户列、`updateCols` 不含租户列、数据租户一致/自动填充；`ScopeWhere` 列须同时进入 `data` 与 `conflictCols` 且值匹配，否则 `invalid_argument`；软删除部分唯一索引需 `WithConflictWhere("deleted_at IS NULL")`（ADR-100） |
| 删除/批量删除/恢复 | `Delete` / `DeleteByIDs` / `Restore` | Delete/Restore 触发；DeleteByIDs 仅存在行逐行触发 | 不参与版本校验 | 追加租户条件；DeleteByIDs 部分命中返回行数 |
| 批量/性能/跨表写逃生口 | `database.QueryBuilder` | 不触发 ORM 钩子 | 不感知版本列 | 不自动注入租户；多租户须显式 `ScopeWhere`（仅带 WHERE 路径；Insert/InsertAll/Upsert 携带 ScopeWhere 返回 `invalid_argument`） |

推荐顺序：常规类型化更新优先 `UpdateChanged`/`UpdatePatch`/`UpdateFields`；需要按列 map 动态改写时用 `UpdateByID`，后台批量任务用 `UpdateByIDs`；`Increment/Decrement`、`Builder.Upsert` 仅作为无钩子/非版本化显式性能路径；底层 `database.QueryBuilder` 须显式接受无钩子/无版本/无自动租户边界。

#### 更新 API 选型配方

```go
package ormwrite

import (
	"context"
	"encoding/json"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// Order 是文档示例模型；实际项目中通常由 make:resource 生成。
type Order struct {
	orm.Model
	Title   string `db:"title"`
	Note    string `db:"note"`
	Version int64  `db:"version"`
}

func (Order) TableName() string { return "doc_order" }

// PatchOrderRequest 展示 PATCH JSON 三态：缺键=None、null=Null、值=Some。
type PatchOrderRequest struct {
	Title orm.Optional[string] `json:"title"`
	Note  orm.Optional[string] `json:"note"`
}

func DecodePatch(data []byte) (PatchOrderRequest, error) {
	var req PatchOrderRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return req, err
	}
	return req, nil
}

type PatchOrderInput struct {
	Title orm.Optional[string] `db:"title"`
	Note  orm.Optional[string] `db:"note"`
}

type UpdateOrderMask struct {
	Title bool `db:"title"`
	Note  bool `db:"note"`
}

// UpdateExamples 展示按场景选择更新 API（仅编译示例，不连接真实数据库）。
func UpdateExamples(ctx context.Context, db *database.DB, current *Order) error {
	repo := orm.New[Order](db)

	// 1. PATCH 局部更新：未提交字段不更新、Some 写值、Null 写 SQL NULL。
	patch := PatchOrderInput{Title: orm.Some("new title"), Note: orm.Null[string]()}
	if _, err := repo.UpdatePatch(ctx, current.ID, orm.PatchOf[Order](&patch)); err != nil {
		return err
	}

	// 2. PUT/字段掩码完整更新：true 的字段按模型值写入。
	mask := &UpdateOrderMask{Title: true, Note: true}
	current.Title = "new title"
	if _, err := repo.UpdateFields(ctx, current.ID, current, orm.FieldsOf[Order](mask)); err != nil {
		return err
	}

	// 3. 读改写只落差异列：before/after 在真实业务中应来自独立快照（避免共享 slice/map/指针）。
	before := *current
	after := *current
	after.Title = "changed"
	if _, err := repo.UpdateChanged(ctx, current.ID, &before, &after); err != nil {
		return err
	}

	// 4. 运行时动态列：仅白名单过滤后的 map 可交给 UpdateByID（禁止直接传请求 map）。
	if err := repo.UpdateByID(ctx, current.ID, map[string]any{"title": "map title"}); err != nil {
		return err
	}
	// 5. 批量更新：UpdateByIDs 版本化仓储会拒绝，非版本化按命中行返回数量。
	if _, err := repo.UpdateByIDs(ctx, []any{current.ID, current.ID + 1}, map[string]any{"title": "batch"}); err != nil {
		return err
	}

	// 版本化仓储：新类型化 API 必须显式传 ExpectVersion。
	versioned := orm.New[Order](db, orm.WithVersionColumn[Order]("version"))
	vpatch := PatchOrderInput{Title: orm.Some("versioned")}
	if _, err := versioned.UpdatePatch(ctx, current.ID, orm.PatchOf[Order](&vpatch), orm.ExpectVersion(1)); err != nil {
		return err
	}
	vm := &Order{Model: orm.Model{ID: current.ID}, Title: "versioned", Version: 1}
	if _, err := versioned.UpdateFields(ctx, current.ID, vm, orm.FieldsOf[Order](&UpdateOrderMask{Title: true}), orm.ExpectVersion(1)); err != nil {
		return err
	}
	return nil
}
```

- `Optional[T]` JSON/表单/校验三态契约见 `docs/adr/ADR-060-阶段二治理-PATCH三态DTO与nullable字段.md`；`None` 不更新、`Some` 更新为值、`Null` 写 SQL NULL（仅 `:nullable` 生成列允许，非可空列在生成 PATCH 校验层以 422 拒绝）。
- 生成器 PATCH 请求的 `Validate()` 对 `Some` 值执行原 `UpdateValidateTag` 规则，空补丁返回 `invalid_argument`；Service 在 `UpdatePatch` 后重新 `Find` 返回最新模型。
- `WithVersionColumn` 仓储使用 `UpdatePatch`/`UpdateChanged`/`UpdateFields` 必须显式传 `ExpectVersion`；版本化 `UpdateByIDs`、`Upsert`、`Increment/Decrement` 返回 `invalid_argument`。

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

### 5.10 CRUD 生成器字段规格、外键、PATCH 与模块路由（v1.7.19–阶段二，ADR-056/057/060）

- `rise make:resource <Name> [--uuid] [--auth=required|none] [--timestamps=laravel|tp51] --field "name:type[:size][:min=N][:default=V][:unique][:nullable][:updatable|no-update][:ref=table.col][:belongs=Struct][:ondelete=action][:onupdate=action]"`（`make:crud` 保留为兼容别名）（可重复或逗号分隔）；类型：`string/text/int/bigint/bool/decimal/uuid/time/jsonb`。`:nullable` 在迁移生成 `.Nullable()`（无默认值时 Create 校验 `required` 放宽为 `omitempty`）并允许 PATCH `null`；`updatable`/`no-update` 显式覆盖字段更新策略；凭证、金额/余额/积分、状态/权限、租户/归属等敏感列默认不进入 PUT/PATCH 更新，仅显式 `updatable` 才开放。
- PUT/PATCH 更新链路（ADR-069）：
  - PUT：`Update<Name>Request`/`Update<Name>Input`/Controller/Service/PUT 路由一致生成；PUT 为完整更新，缺失可更新字段按 Go 零值写入；Service 在 `db.Transaction` 内用 tx 重建仓储执行 `UpdateFields(ctx, id, model, orm.FieldsOf[model.X](mask))` 后再 `Find` 返回最新模型（去除前置非原子 `Find`；0 行仍返回 `ErrNotFound`）。
  - PATCH：`Patch<Name>Request` 仅含可更新字段，类型 `orm.Optional[T]`（JSON 缺键=None、null=Null、值=Some；`Validate()` 对 Some 投影执行 `UpdateValidateTag`，空补丁/非 nullable null 返回 `invalid_argument`）；`Patch<Name>Input` 带 `db` 标签；Service 在 `db.Transaction` 内 `UpdatePatch(ctx, id, orm.PatchOf[model.X](&in))` 后 `Find` 返回最新模型；Controller 先 `ctx.Bind` 再 `req.Validate()`；路由注册 `PATCH /<table>/{id}`；敏感/禁改字段仍不进入更新。无可更新字段时 PUT/PATCH 均返回 `invalid_argument`。
  - 生成测试（ADR-069/071）：除 `validate/<table>_test.go`、无 DB 的 `controller/<table>_test.go`（响应 DTO 字段/敏感列排除）与 `routes/<table>_test.go`（auth nil panic、未认证 401）外，生成 `service/<table>_integration_test.go`（`//go:build integration`，`RISEGO_TEST_PG_DSN` 隔离 schema 覆盖 Create/Find/Paginate/Update/Patch/Delete、UUID 主键、nullable PATCH 与 BelongsTo Preload）。
  - 生成项目迁移接线：Starter 生成 `database/migrations/migrations.go`（`migrations.All()` 返回 `rise:generated` 标记区迁移），bootstrap 向 `cli.Options.Migrations` 注入；`make:resource` 原子追加标记区并保留手工条目，e2e 运行生成项目 `go run . migrate` 与 `go test -tags integration ./app/...`。
  - 当前生成模型字段为值类型，SQL `NULL` 读回按 ORM 现有映射归零；`:nullable` 仅影响列可空性、Create 校验与 PATCH null 校验，响应 DTO 不区分 NULL 与零值（需要时用自定义 DTO/查询；可空响应 DTO 另立项）。
- 关联生成边界（O07，ADR-069）：当前仅 `belongs=Struct` 生成 BelongsTo 声明，生成 Service 对声明关系在 `Find`/`Paginate` 显式 `Preload`；不默认 `WithAutoPreload`，响应 DTO 仍只含本表字段（避免泄漏目标模型敏感列）。HasMany/HasOne/ManyToMany 及 UUID 主键目标模型仍需按 §5.7 手工声明（含租户策略）；生成器默认主键为 `int64`；`make:resource --uuid`（兼容 `make:crud --uuid`）显式生成 UUID 主键（ADR-071：`orm.UUIDModel` + `orm.WithUUIDPK` + `t.UUID`/`Raw` 默认 `gen_random_uuid()`，路径参数使用 `ParamUUID`，响应/DTO 主键为 string），关系目标仓储的额外选项仍需按 §5.7 显式声明。未通过 `--field` 扩展反向关系/中间表生成，因为单模型列规格无法可靠推断目标主键、外键列、中间表与租户模式；需要时另立显式 `make:relation` 设计。
- 模块路由与目录参数：`--dir <module>` 仅接受小写字母开头、`a-z0-9_` 组成的模块标识符（生成模块入口时拒绝 Go 关键字/`main`/`common`）；`make:resource`（`make:crud` 兼容别名）与单项 `make:model/service/controller/validate` 均生成到 `app/<module>/...`（单项生成可独立编译最小骨架）。路由生成到 `app/<module>/routes/<table>.go`（`package routes`，导出 `Register<Name>Routes(g, ctrl, auth)`，认证包装由生成的 `bootstrap/modules_gen.go` 显式传入，starter 导出 `routes.RequireAuth`），不再写入根 `routes`；生成器先预检全部目标冲突并独占创建，失败回滚且不留下半套文件，已有文件不覆盖。生成器自动创建/维护 `app/<module>/module.go` 与 `bootstrap/modules_gen.go` 标记区（不修改 `bootstrap/app.go`/根 routes）；可先用 `rise make:module <module>` 创建标准模块骨架（与 `make:resource` 可任意顺序；生成器对已生成的模块骨架幂等跳过/补齐，保留已生成的资源注册，用户手写文件仍 conflict 拒绝覆盖；详见 docs/02 §8/ADR-061/ADR-073）。`--auth=none` 仅本地学习/原型（默认 `required`；生成路由不接收认证包装并带 `//rise:auth=none` 标记，`rise doctor --security` 告警，禁止生产默认推荐）；`--timestamps=tp51` 生成 `create_time/update_time/delete_time` 列：迁移调用 `schema.TP51TimestampsTZ(t)`（等价于 `TimestampTZNow`/`TimestampTZ("delete_time").Nullable()`）且唯一索引 `WHERE delete_time IS NULL`，Service 注入 `orm.WithTP51Timestamps[model.X]()`（等价于 `WithTimestampColumns`/`WithDeletedAtColumn`，与显式选项混用构造期 panic；默认仍为 `laravel`：`TimestampsTZ`/`SoftDeletesTZ`/`deleted_at IS NULL`；不新增全局配置）。
  - `decimal`：Go `decimal.Decimal`，迁移 `t.Decimal(col, precision, scale)`；可写 `amount:decimal[:precision[:scale]]`（默认 `20,2`，precision 1..1000、scale 0..precision），校验 `required`/`omitempty`；合法样本 `decimal.RequireFromString("12.34")`。
  - `uuid`：Go `string` + `t.UUID(col)`，校验 `required,uuid`/`omitempty,uuid`；合法样本标准 UUID 字符串。
  - `time`：Go `time.Time` + `t.TimestampTZ(col)`，校验 `required`/`omitempty`；合法样本 `time.Date(...)`。
  - `jsonb`：Go `map[string]any` + `t.JSONB(col)`，校验 `required`/`omitempty`；合法样本 `map[string]any{"key":"value"}`。
  - `min=` 仅支持 `string/text`；数字长度/精度参数仅 `string`（长度）与 `decimal`（precision/scale）。
- 外键与 BelongsTo（ADR-057）：
  - `ref=table.column`：仅 `int/bigint/uuid/string` 字段允许声明；迁移生成 `t.ForeignKey("col", "table", "column")`，可选 `ondelete=`/`onupdate=`（`cascade/restrict/set_null/set_default/no_action`，生成对应动作链）。
  - `belongs=Struct`（必须同时声明 `ref`）：模型追加关系字段（字段名与目标类型为 `*Struct`，标签 `db:"-"` 与 `json:"-"`）；生成 Service 通过 `new<Name>Repo(exec database.Executor)` 工厂注入 `orm.WithBelongsTo[model.Order, model.User]("User", "UserID", "id", orm.New[model.User](exec))`（占位名按实际模型替换），并在 `Find`/`Paginate` 显式 `.Preload("User")`（不默认 `WithAutoPreload`）。示例：

```text
rise make:resource Order --field "title:string:64,user_id:bigint:ref=user.id:belongs=User:ondelete=cascade"
```

  - 约束：`belongs` 目标模型须已生成在同一 `app/<moduleDir>/model` 包；生成器在写入前预检目标类型声明（缺失返回 `invalid_argument` 且不落盘），并在目标生成 Service 的仓储启用 `WithTP51Timestamps` 时把该预设传播到关系子仓储与生成集成测试（手写目标仓储/自定义列仍须显式声明选项）；生成 Controller 响应 DTO 仍只含本表字段，Service 默认对声明关系显式 `Preload`（不嵌套进 DTO）；`HasMany`/`HasOne`/`ManyToMany` 及 UUID 主键目标模型仍需手工声明/选项（默认 int64；`--uuid` 生成 UUID 主键，见 ADR-071）。
  - 外键字段校验：`int/bigint` 声明 `ref` 且未设 `default` 时 Create 校验 `required`、有默认值则 `omitempty`；Update 为 `omitempty`；样本合法 `1`/非法 `0`。
- 生成表始终带软删除列（`deleted_at`）。`:unique` 不再生成列级 `UNIQUE`，而是在 `SoftDeletesTZ()` 后生成 `t.UniqueIndex("col").Where("deleted_at IS NULL")`；手工模型配方相同：

```text
t.String("username", 32)
t.UniqueIndex("username").Where("deleted_at IS NULL")
```

  这样软删除记录不占用唯一值，活跃行仍受唯一约束；已有项目需重新生成 CRUD/迁移或手工应用该配方（ADR-056）。该部分唯一索引上的冲突更新 MUST 使用 `UpsertWithOptions` 显式传入匹配谓词（`database.WithConflictWhere("deleted_at IS NULL")`，ORM `Builder.UpsertWithOptions` 透传）；普通 `Upsert` 在唯一匹配的部分唯一索引存在时仅在非事务执行器（`*DB`）下自动推断该谓词重试一次（兼容回退），事务执行器（`*Tx`）内遇到 42P10 时当前事务已中止，不做目录查询推断，直接返回 `conflict`（HTTP 409，`Meta.sqlstate=42P10`）并提示改用显式谓词（ADR-100/101）。
- 模板按字段需要引入 `github.com/shopspring/decimal` / `time` import；未使用新类型/外键/关联时生成物保持原有代码形态。

---

## 5.10 ORM 查询、软删除与 Scope 增量辅助（V2.0/ADR-077）

以下为显式增量便利方法（不替代 §0.1 默认路径，不改变既有 `Delete` 软删除/`Unscoped`/`Field`/默认严格范围语义）：

| 方法 | 语义与边界 |
| --- | --- |
| `Builder.Value(ctx, col) (any, error)` | 单行单列读取（内部等价 `Limit(1)`，默认严格下放行）；未命中 `errs.ErrNotFound`；不能与显式 `Field` 混用（`invalid_argument`）；返回驱动值（`any`），需要类型断言 |
| `Builder.Column(ctx, col) ([]any, error)` | 多行单列读取；默认严格下必须显式 `Limit/Page/NoLimit`（缺失 `invalid_argument` 且 0 SQL），仅显式逃生口恢复 `LIMIT 0` 安全空集；空结果返回非 nil 空切片；不能与 `Field` 混用；不执行行映射/预加载 |
| `Builder.Chunk(ctx, size int, fn func([]T) error) error` | 按主键 keyset 分块（自身提供范围，默认严格下放行；`size>0`/`fn!=nil`）；不得与 `Limit/Page/NoLimit` 混用；默认主键升序，显式排序初版仅允许主键单列 `Asc/Desc`（其他/多列 `invalid_argument`）；keyset 条件经 `ScopeWhereCompare` 放入受保护 scopes，`WhereOr` 无法绕过；Join 下必须显式 `Field` 指定主表列（否则 `invalid_argument`，避免 `SELECT *` 同名列覆盖主键与游标，ADR-101）；每块执行现有映射与预加载计划；`fn` 错误立即停止；不承诺跨块事务快照一致；显式 `Field` 必须包含主键列 |
| `Builder.OnlyTrashed() *Builder[T]` | 仅启用软删除的模型可用（否则延迟 `invalid_argument`）；将默认 `deleted_at IS NULL` 替换为受保护 `deleted_at IS NOT NULL`（不能同时出现两条件）；仍叠加租户 scopes；与 `Unscoped` 双向互斥（`invalid_argument`）；重复调用幂等 |
| `Builder.Scope(scopes ...Scope[T]) *Builder[T]`、`type Scope[T] func(*Builder[T])` | 普通 Go 函数按传入顺序应用，无反射/标签扫描/包级状态；nil scope 忽略；不绕过租户/软删除约束；可复用模型包范围函数 |
| `Repository.ForceDelete(ctx, id) error` | 按主键物理 `DELETE`（不附加 `deleted_at` 条件、可清理已软删行）；租户 fail-closed（缺租户 `unauthorized`，SQL 带租户条件）；影响 0 行 `errs.ErrNotFound`；触发 `BeforeDelete/AfterDelete`（Hook 目标经 `Unscoped().Where(pk,id).First` 加载；Before 错误不删除，After 错误传播）；不改变普通 `Delete` 的软删除行为 |

所有延迟构建错误（`OnlyTrashed` 无软删/互斥等）在任意终结方法执行 SQL 前返回；定位/错误继续遵循 `errs` 约定（非法参数 `invalid_argument`，未命中 `ErrNotFound`）。租户 fail-closed 与 `Hooks` 语义沿用 §5.1/ADR-059。不新增 `Collection`/多态/嵌套预载/关联统计（P2 评估）。

---

## 6. 分页（已定）

```text
page, err := repo.Query(ctx).Where("status", 1).Paginate(ctx, page, 15)
// page.Items / Total / Page / PerPage / LastPage()
```

- `Paginate` 执行 count + data 两条 SQL，不保证同一快照强一致，文档声明。
- `Paginate` 的 `perPage` 与 `CursorPaginate` 的 `limit` 限定 1..100（v1.7.9），超限返回 `invalid_argument`；脚手架生成 Controller 将 HTTP `per_page` clamp 到 1..100。
- `CursorPaginate` 与 `Paginate` 均执行统一预加载/关系加载计划（ADR-046）：`CursorPaginate` 先裁剪到 `limit` 并编码 `NextCursor`，再对最终返回项执行关系与命名预加载器（探测行不参与加载，加载器修改不回写游标）；空结果/无行同样先校验名称。keyset 条件位于受保护 scopes（`WhereOr` 不吞游标；int64 用 `ScopeWhereCompare`，UUID composite 用 `ScopeWhereRaw`），keyset 排序与比较列使用主表限定名（`table.pk`），Join 下不产生列歧义；Join 下 `CursorPaginate` 必须显式 `Field` 指定主表列（否则 `invalid_argument`，避免 `SELECT *` 同名列覆盖模型主键与游标，ADR-100/101）。
- `Total > 10000` 文档推荐 keyset；`Cursor` P1。
- `Builder.Chunk`（V2.0/ADR-077）以主键 keyset 分块（每块 `LIMIT size` + 受保护主键比较 scope，主键同样使用主表限定名避免 Join 歧义，ADR-100），不承诺跨块快照一致；不能与 `Limit/Page/NoLimit` 混用，显式排序仅允许主键单列 `Asc/Desc`；`size<=0`/`fn==nil`/Join 未显式 `Field`/非法排序/混用返回 `invalid_argument`（ADR-101）。
- HTML 分页输出（V2.0/ADR-076）：`(*paginate.Result[T]).PageInfo(baseURL)` 返回 `PageInfo{Page,PerPage,Total,BaseURL,Query}`；`paginate.Links(PageInfo, opts...)` 只生成受控 `<ul class="pagination">`（页码参数默认 `page`，`WithPageParam`/`WithPrevNextLabels` 可调，默认当前页左右各 2 页并以首尾页/省略号折叠其余页码，`WithWindow` 可调窗口），保留非页码查询参数并排除原页码参数，URL/参数/文案全部转义，`BaseURL` 仅允许站内本地路径/查询（含 scheme/host、反斜杠、控制字符或编码斜杠混淆为 `//` 开头的值回退为仅查询参数链接 `?page=N`，ADR-094），`Page` 越界钳制到 `[1,LastPage]`；`Total<=0`/`PerPage<=0`/单页返回空 HTML。Web/Admin Starter 经 `WithViewFuncs` 显式注册 `pagination`（应用层组合 `paginate.Links`），`view` 不依赖 `paginate`；仅该受信函数返回 `template.HTML`，普通变量保持自动转义。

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
2. 事务内误用 `db`：Debug 构建 `WithTxGuard` 检测并 panic（覆盖 `Query/Exec/Raw/QueryRaw/QueryObserved/ExecObserved` 与 `Table` 路径）；检测在 SQL 构建/范围校验之前执行，不会被严格范围错误掩盖（ADR-088/100）。
3. 闭包 error → 回滚；panic → 回滚后重抛（Recover 转 500）。
4. 提交失败 MUST 返回调用者。
5. 嵌套：`tx.Transaction` 用 `SAVEPOINT`，默认两层，超过三层（创建第 4 层）Warn 告警。错误传播契约（v1.3.3 CORE-005 明确，v1.7.x ADR-037 加固）：
   - 普通内层失败执行 `ROLLBACK TO SAVEPOINT` + `RELEASE SAVEPOINT` 并将错误**返回给调用方**；调用方捕获错误后继续返回 nil → 外层可提交；调用方透传错误 → 外层整体回滚。
   - panic 一律整体回滚并向上传播；v1.7.7 起嵌套层 panic 在重抛前先回滚到本层 SAVEPOINT 并丢弃本层 OnCommit 回调（外层 recover 后提交不会包含内层写入）。
   - 清理失败（`SAVEPOINT` 创建、`ROLLBACK TO SAVEPOINT`、`RELEASE SAVEPOINT` 失败）或内层返回序列化冲突/死锁（40001/40P01，需整事务重试）时，根事务被标记为 **broken** 并不可提交：外层即使捕获错误返回 nil，`DB.Transaction` 也会回滚并返回失败；清理失败的顶层错误为 `internal_error`（cause 链保留原始业务错误与清理错误），普通 40001/40P01 保留 `db.deadlock` 供 `WithRetry` 识别。
6. 隔离级别选项 `database.Isolation(Serializable)`；默认 ReadCommitted。
7. 序列化冲突（40001）提供 `db.WithRetry(3, fn)` 指数退避，仅幂等操作。
8. ctx 取消 MUST 回滚并释放连接（测试覆盖）。
9. 事务后钩子（ADR-003/050/083）：`tx.OnCommit(func())`（`DB.Close()` 在 `WaitOnCommit` 后停止 worker 并排空队列，ADR-099）；事件侧 `bus.DispatchAfterCommit(ctx, tx, event)` 显式传 tx，**删除**「检测 ctx 无事务自动派发」语义。OnCommit 为进程内尽力交付；有界队列满时默认降级执行（不丢弃、不阻塞提交路径），溢出 goroutine 并发上限默认 64（`WithOnCommitOverflowLimit(n)`：n>0 显式上限，n<=0 回退默认 64，达到上限后在当前提交路径内联执行，不存在无界 goroutine 路径，ADR-083）；`database.WithOnCommitOverflow(database.OnCommitOverflowSync)` 可显式同步降级，`WithOnCommitFailureHandler` + `Tx.OnCommitError` 观测失败；事件 `event.WithErrorHandler` 观测异步监听失败；关键持久事件 MUST 使用 `queue.DispatchTx`（ADR-042/050）。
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
- 表达式拒绝 `;`、`--`、`/* */` 与控制字符；注释/Default 字符串单引号转义（Default 允许连字符与单引号，仅拒绝 NUL）；标识符走 `database.QuoteIdent`；表名 MUST 单段或 `schema.table`（三段表名构造期 panic），列名 MUST 单段（ADR-099/100）。
- `Column.Default` 数字字面量识别：字符串仅匹配 `^[+-]?(?:(?:0|[1-9]\d*)(?:\.\d+)?|\.\d+)$` 时裸输出（保留 `"1.25"`/`"0.00"` 数值语义），`"-"`/`"+"`/`"-."` 等按字符串字面量安全加引号，`"007"` 保留前导零按字符串输出（ADR-100）；需要函数默认值用 `TimestampTZNow`/`TimestampsTZ`/`Raw`。
- `Column` 修饰链（`Nullable/Unique/Default/Comment/Index`）绑定列索引、与调用顺序无关（`.Nullable().Unique()` 与 `.Unique().Nullable()` 等价）；列级 `Index()` 复用表级 `Index` 的安全命名（63 字节截断+哈希、去 schema 前缀）；列名参数必须为单段标识符（表名才允许 `schema.table`）；`String` 长度 >0、`Decimal` 精度 1..1000 且标度 0..精度在构造期校验；`AddColumn` 片段拒绝分号/注释/换行（ADR-099）。
- `Index`/`ForeignKey` 链式方法须在 `Create` 回调内调用，构建在回调返回后统一完成。

命令：`app migrate / migrate:status / migrate:rollback / migrate:fresh（生产拒绝，--force）`、`rise make:migration`；`migrate` 与 `migrate:fresh` 的 `_destructive` 迁移需 `--allow-destructive`，旧 checksum 回滚需 `--allow-legacy-checksum`。

1. 版本表 `rise_migrations(version, name, batch, applied_at, checksum)`（v1.7.9 增加 checksum，老表自动补列并扩为 `VARCHAR(128)` 以容纳 v2 双向哈希）。版本表限定名在首次解析时固定：`search_path` 中已有可见 `rise_migrations` 时沿用其 schema，否则落到 `current_schema()`；多段 `search_path`（如 `tenant_x,public`）下不会在首段新建空版本表遮蔽已有历史；`Status` 为纯只读（不持 advisory 锁、不执行 DDL、缺表返回全部未应用，`StatusRow.AppliedAt` 为 UTC RFC3339Nano）（ADR-100）。
2. 执行前互斥：PostgreSQL `pg_try_advisory_lock`（多实例测试覆盖，可取消/带等待超时）。
3. 每个迁移必须有 Up + Down；迁移整体包事务（PostgreSQL DDL 可事务化，失败整体回滚）。v1.7.9 起执行前先构建并校验全部迁移（含 checksum/破坏性门禁），任一构建失败不会执行前序 DDL。
4. checksum v2 对 Up 与 Down 做域分离与长度前缀哈希（`v2:<sha256>`）；已应用迁移再次构建任一分支不一致返回 `conflict`。旧 Up-only 记录在 `Migrate` 校验 Up 后升级，Down 无法构建时保留旧值并告警；`Rollback/Fresh` 默认拒绝旧格式并要求先升级，或显式 `AllowLegacyChecksum()` 仅校验 Up（ADR-099）。
5. 迁移锁等待超时可用 `(*Runner).WithLockTimeout(d)` 配置（不截断迁移执行阶段）：advisory lock 等待超时返回 `timeout`。
5.1 迁移名称必须非空且唯一；版本表存在已应用但不在当前迁移清单的记录时返回 `conflict`；`Rollback/Fresh` 在执行任何 Down 前一次性预检全部目标批次（存在性、不可逆、双向 checksum、Down/Up 构建与 `_destructive` 门禁），预检失败不产生业务 DDL；`Fresh` 视已应用的 `_destructive` 为此前已批准，仅待应用破坏性迁移需显式允许（ADR-099）。等待迁移锁超时为 `timeout`(504)，被父 ctx 取消为 `client_closed`(499)（ADR-100）。
6. 破坏性操作文件名标 `_destructive`，执行需 `--allow-destructive`。
7. 不可逆迁移文件头 `// irreversible: true`，rollback 拒绝并提示。
8. 迁移文件仅 DDL 与必要回填；业务数据迁移走 `db:seed` 或独立脚本。

---

## 9. 连接池与运行参数（已定）

| 项 | 默认 | 说明 |
| --- | --- | --- |
| MaxConns | 20 | `Options.MaxConns` 优先；为零值时若 DSN 显式配置 `pool_max_conns` 则尊重 DSN，否则 20 |
| MinConns | 2 | `Options.MinConns` 优先；为零值时若 DSN 显式配置 `pool_min_conns` 则尊重 DSN；默认 2 且不超过 MaxConns |
| ConnMaxLifetime | 30m | `Options.ConnMaxLifetime` 优先；为零值时若 DSN 显式配置 `pool_max_conn_lifetime` 则尊重 DSN，否则 30m（兼容 PGBouncer） |
| 查询超时 | 默认不强制 | 调用方 ctx 或显式 `database.WithQueryTimeout(d)`（默认 0 关闭；Rows 在 Close 或迭代耗尽时释放派生 ctx） |
| 慢 SQL 阈值 | 200ms | Warn 结构化日志（table/op/duration_ms/占位 SQL）+ 指标；`database.WithSlowQueryThreshold` 可调；ORM 读写经 `ObservedExecutor` 统一观测；queue/cache/session/rbac 经 `QueryObserved/ExecObserved` 传固定表名标签；`sqlOp` 解析 `WITH` 主语句与写 CTE（写操作不再记为 `select`）；查询耗时与错误覆盖行迭代阶段（EOF/`Err`/`Close` 收尾），`Err()` 在 Scan 失败后立即返回标准错误；调用方 MUST 关闭返回的 `Rows`（ADR-099/100） |
| SQL 日志 | 仅 Debug | 参数脱敏（S18） |
| 启动重试 | 默认 0（不重试） | 显式 `Options.ConnectRetries` + `Options.ConnectRetryBackoff` 开启；运行期不静默重试 |

所有 SQL MUST 携带 ctx；MUST NOT 用 `context.Background()` 执行查询。

- 连接池统计：`database.DB.PoolStats()` 返回 used/idle/max。
- 错误映射：唯一冲突（23505）→ `db.unique_violation`，序列化冲突/死锁（40001/40P01）→ `db.deadlock`，`statement_timeout`（57014）→ `timeout`(504)，`ON CONFLICT` 冲突目标无法匹配（42P10）→ `conflict`(409, `Meta.sqlstate=42P10`)；`WithRetry` 识别规范错误与 40001/40P01，ctx 取消/超时分别映射 `client_closed`(499)/`timeout`(504)。
- 健康检查与关闭：`DB.Ping` 走 pgx 连接池 Ping 并返回标准 `*errs.Error`；`DB.Close` 关闭连接池并等待 OnCommit 有界队列排空。
- 组件错误保留：上层组件（cache/session/migrate/auth/pgrecorder/Redis 驱动）补充上下文时 MUST 保留已标准化 `*errs.Error` 的 Code/Status（不被二次包装为 `internal_error`），ctx 取消/超时统一映射 499/504（ADR-100）。

---

### 9.1 数据层错误与批量写入补充（v1.7.7）

- `InsertAll` 在执行前校验首行列非空与全部行列键集合一致，避免除零 panic 与写到中途失败产生部分批次；
  分批写入跨批非原子（非事务 Executor 下前块提交不回滚），需整体原子请置于事务内（GoDoc 已注明，ADR-100）。
- 热路径 `session/database.LoadVersion`、`cache/database.Get/Exists/Incr` 与 `auth/rbac` 权限查询改用 `QueryObserved` + 行扫描（避免 `QueryRaw` 的 map 物化分配并携带表名观测标签，ADR-100）。
- 分布式锁 `AcquireLock`/`ExtendLock` 跨 redis/memory/database 驱动统一最小 TTL 为 1ms（子毫秒返回 `invalid_argument`）；`ReleaseLock` 冲突返回 `conflict`(409)（ADR-100）。
- `database.Scan` 与 ORM `Get/First/CursorPaginate/Chunk` 对 `Rows.Values()`/`Rows.Err()` 错误统一走 `wrapDB` 返回 `*errs.Error`；`observedRows.Err()` 在 Close 前即可反映 Scan/Values 错误（ADR-100）。
- `QueryBuilder.First/Value`、`DB/Tx.Query/Exec` 统一返回 `*errs.Error`；`wrapDB` 透传所有已标准化错误。
- `QueryBuilder.InsertGetID` 纳入 TxGuard 与慢查询/指标观测。
- 队列 `RetryFailed` 在单事务内恢复 `max_attempts/priority/trace_id`（`FailedJob.TraceID` 可读取）。
- 慢查询日志与指标使用 `WithSlowQueryThreshold` 配置阈值（`metrics.ObserveDBQueryWithSlowThreshold`）。
- RBAC 权限缓存（v1.7.9）：`NewStoreWithCache` 仅限单实例且共用同一 Store 实例，写操作只清空本实例缓存；多实例/多进程必须使用实时查库的 `NewStore` 或应用自建共享失效机制。
- OnCommit 执行器（v1.7.9；ADR-083 加固）：`database.New` 默认启用有界执行器（Workers=2、Queue=256，可用 `WithOnCommitConfig` 覆盖）；R-07/ADR-042 起队列满降级执行并记 Warn（不丢弃、不阻塞提交路径；`WaitOnCommit`/`DB.Close` 仍等待）。V2.0/ADR-083 起溢出 goroutine 并发上限默认 64，`WithOnCommitOverflowLimit(n)` 的 n>0 使用显式上限、n<=0 回退默认上限，达到上限后在提交路径内联执行（不丢弃、不新增 goroutine，可能短暂阻塞该提交）；ADR-050 的 `WithOnCommitOverflow`（显式 Sync 同步降级）、`WithOnCommitFailureHandler`/`Tx.OnCommitError` 失败观测与 `event.WithErrorHandler` 保持；`DB.Close` 默认 5s 宽限排空；仍为进程内尽力交付，关键持久事件使用 `queue.DispatchTx`。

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

	"github.com/baibanser/risego/v2/database"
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
- OnCommit 溢出 goroutine 上限 `WithOnCommitOverflowLimit(n)`（V2.0/ADR-083：默认上限 64；n>0 显式上限，n<=0 回退默认 64；超限时溢出回调内联执行不新增 goroutine；不再允许无界扩张）。
- 关联加载预解析父键字段索引（空父集仍不校验父字段）；`Create`/`Save` 复用单一 `now`；Patch 对 nil `*Optional[T]` 返回 `invalid_argument`。
