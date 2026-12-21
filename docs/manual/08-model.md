# 第 9 章 模型

RiseGo 没有 ThinkPHP 风格的 ActiveRecord 基类：`orm.Repository[T]` 是模型读写入口，模型本身只是带 `db` 标签的 Go 结构体，领域行为写成普通方法。反射只用于结构体字段到列的映射，并缓存元数据；不存在按方法名派发的获取器、修改器或运行时动态属性。本章说明模型定义、写入方式、关联、时间戳与软删除。

## 本章解决什么

- 把一个 TP5.1 模型改写为结构体加仓储，并保持字段类型明确。
- 根据场景选择 `Create`、`Save`、`UpdateFields`、`UpdatePatch` 等写入入口。
- 理解 PATCH 的“缺键不改、显式 NULL、值更新”三态。
- 用声明式关系加显式 `Preload` 加载关联，避免 N+1。
- 处理 Laravel 风格时间戳与 TP5.1 旧表时间戳，理解软删除与物理删除。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 模型定义 | 继承 `Model`，依赖表名推断 | `struct` + `db` 标签 + `TableName()` | 字段和类型在编译期确定 |
| 主键 | 隐式 `id`，可配置 | 默认 `int64` 自增；UUID 需显式开启 | `orm.UUIDModel` 配 `WithUUIDPK[T]()` |
| 保存 | `$user->save()` 根据是否新增自动判断 | `Create` / `Save` / `UpdateByID` | `Save` 主键非零时走全列更新 |
| 局部更新 | `->data([...])->update()` | `UpdatePatch` + `orm.Optional[T]` | 三态区分缺键、`null` 和值 |
| 时间戳 | 全局或模型属性控制 | 仓储选项显式控制列名 | TP 旧表用 `WithTP51Timestamps[T]()` |
| 软删除 | `SoftDelete` trait | `orm.Model.DeletedAt` + 自动过滤 | `Delete` 软删，`ForceDelete` 物理删 |
| 关联 | `hasMany`/`belongsTo` 动态关系 | `WithHasMany` 等 + `Preload("字段")` | 关系字段必须导出且标记 `db:"-"` |
| 模型事件 | `before_insert` 等回调 | `orm.Hooks[T]` 显式注册 | `After*` 错误默认不回滚已写数据 |

TP5.1 的 ActiveRecord 写法短小但依赖运行时状态：

```php
<?php
$user = User::get(1);
$user->nickname = 'Tom';
$user->save();
User::create(['nickname' => 'Alice']);
User::destroy(1);
```

## RiseGo 用法

### 定义模型与仓储

推荐嵌入 `orm.Model`，它由 `ID`、`CreatedAt`、`UpdatedAt`、`DeletedAt` 组成。表名默认取结构体名的 snake_case 单数形式，显式 `TableName()` 更适合迁移期对齐旧表。

```go
package modeldemo

import "github.com/baibanser/risego/v2/orm"

type User struct {
	orm.Model
	Username string `db:"username"`
	Email    string `db:"email"`
	Status   int    `db:"status"`
}

func (User) TableName() string { return "user" }
```

模型只描述结构和关系字段，不负责读取请求、执行 SQL 或隐式查库。`orm.New[T](exec)` 接受 `database.Executor`，因此同一个工厂既可用于 `*database.DB`，也可用于事务中的 `*database.Tx`。

### 字段类型、主键与时间戳

金额不要使用 `float32`/`float64`：ORM 模型含浮点字段会在构造期报错，应使用 `decimal.Decimal` 或数据库精确数值类型。时间统一 `time.Time` 配 `timestamptz` 与 UTC；JSONB 使用 `map[string]any`。

| 场景 | 推荐写法 | 说明 |
| --- | --- | --- |
| 自增主键 | 嵌入 `orm.Model` | 默认 `int64`，`Create` 回填 ID |
| UUID 主键 | 嵌入 `orm.UUIDModel` + `orm.WithUUIDPK[T]()` | 数据库 `gen_random_uuid()` 生成并回填字符串 ID |
| 金额 | `decimal.Decimal` | 禁止浮点字段和浮点默认值 |
| TP5.1 旧表 | `orm.WithTP51Timestamps[T]()` | 映射 `create_time`/`update_time`/`delete_time` |

每个仓储单独传入时间戳选项，没有全局开关；事务内重建仓储时要重复同样的选项。迁移 DDL 可用 `schema.TP51TimestampsTZ(t)` 生成对应列。

```go
package modellegacy

import (
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type LegacyOrder struct {
	orm.Model
	Title string `db:"title"`
}

func (LegacyOrder) TableName() string { return "legacy_order" }

func NewLegacyOrderRepo(exec database.Executor) *orm.Repository[LegacyOrder] {
	return orm.New[LegacyOrder](exec, orm.WithTP51Timestamps[LegacyOrder]())
}
```

DDL 侧可用 `schema.TP51TimestampsTZ(t)` 生成三列。`WithTP51Timestamps` 不能与 `WithTimestampColumns`/`WithDeletedAtColumn` 在同一个 `orm.New` 中混用；重复传入同一预设是幂等的。

### 创建、查询与更新

`Create` 回填主键与时间戳；`Find` 未命中返回 `errs.ErrNotFound`，不会返回零值加 `nil`。列表查询仍要遵守第 8 章的严格读取范围。

```go
package modelwrite

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type Article struct {
	orm.Model
	Title  string `db:"title"`
	Body   string `db:"body"`
	Status int    `db:"status"`
}

func (Article) TableName() string { return "article" }

func CreateArticle(ctx context.Context, db *database.DB, title string) (*Article, error) {
	a := &Article{Title: title}
	if err := orm.New[Article](db).Create(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

func FindArticle(ctx context.Context, db *database.DB, id int64) (*Article, error) {
	return orm.New[Article](db).Find(ctx, id)
}

func RenameArticle(ctx context.Context, db *database.DB, id int64, title string) error {
	return orm.New[Article](db).UpdateByID(ctx, id, map[string]any{"title": title})
}
```

`Save` 是“持有完整模型时”的入口：主键为零走插入，非零走全列更新，因此会写回零值。需要只更新部分列时，优先用下面的类型化补丁 API，而不是直接把请求 map 传给 `UpdateByID`。

### PATCH 三态与事务内回查

`orm.Optional[T]` 用 `None`、`Some`、`Null` 表达三态：JSON 缺键不更新，普通值更新为值，`null` 写 SQL NULL（仅允许可空列）。生成器的 PATCH 请求还会执行字段校验并拒绝空补丁。

```go
package modelpatch

import (
	"context"
	"encoding/json"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type Profile struct {
	orm.Model
	Nickname string `db:"nickname"`
	Bio      string `db:"bio"`
}

func (Profile) TableName() string { return "profile" }

type PatchProfileInput struct {
	Nickname orm.Optional[string] `json:"nickname" db:"nickname"`
	Bio      orm.Optional[string] `json:"bio" db:"bio"`
}

func PatchProfile(ctx context.Context, db *database.DB, id int64, payload []byte) (*Profile, error) {
	var in PatchProfileInput
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, err
	}
	repo := orm.New[Profile](db)
	if _, err := repo.UpdatePatch(ctx, id, orm.PatchOf[Profile](&in)); err != nil {
		return nil, err
	}
	return repo.Find(ctx, id)
}
```

生产代码把更新与回查放进同一个 `db.Transaction` 时，闭包内必须用 `tx` 重建仓储：`repo := orm.New[Profile](tx)`，不要在闭包里再次引用外层 `db`。PUT 语义不同：生成器使用 `UpdateFields` 和布尔字段掩码写完整更新。启用 `WithVersionColumn[T]()` 的仓储还必须显式传 `orm.ExpectVersion(v)`。

### 关联声明与预加载

关系用仓储选项声明，查询时用 `Preload` 显式选择；`WithAutoPreload` 默认关闭。声明式加载走批量 `IN` 查询，不会按父行逐条查库。

```go
package modelrel

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type User struct {
	orm.Model
	Name  string `db:"name"`
	Posts []Post `db:"-"`
}

func (User) TableName() string { return "user" }

type Post struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
	User   *User  `db:"-"`
}

func (Post) TableName() string { return "post" }

func LoadUsersWithPosts(ctx context.Context, db *database.DB) ([]User, error) {
	postRepo := orm.New[Post](db)
	userRepo := orm.New[User](db,
		orm.WithHasMany[User, Post]("Posts", "ID", "user_id", postRepo),
	)
	return userRepo.Query(ctx).Preload("Posts").Limit(20).Get(ctx)
}
```

关系字段必须导出且带 `db:"-"`；HasMany/ManyToMany 类型精确为 `[]C`，HasOne/BelongsTo 为 `*C`。`Field`、`Distinct`、`GroupBy`、`Having`、`Join` 与关系预加载互斥，因为投影可能缺少加载所需的父键。

### 软删除、恢复与钩子

普通 `Delete` 只写删除时间列，查询自动追加 `deleted_at IS NULL`。`Unscoped` 移除该过滤，`OnlyTrashed` 只看已软删行，`ForceDelete` 执行物理 DELETE 并保留钩子与租户边界。

```go
package modellifecycle

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type Note struct {
	orm.Model
	Title string `db:"title"`
}

func (Note) TableName() string { return "note" }

func Trashed(ctx context.Context, db *database.DB) ([]Note, error) {
	return orm.New[Note](db).Query(ctx).OnlyTrashed().Limit(20).Get(ctx)
}

func Purge(ctx context.Context, db *database.DB, id int64) error {
	return orm.New[Note](db).ForceDelete(ctx, id)
}
```

`orm.Hooks[T]` 通过 `BeforeCreate`、`AfterUpdate` 等方法显式注册回调。`Before*` 返回错误会中止 SQL；`After*` 返回错误默认不会回滚已执行写入，需要回滚时必须放进 `db.Transaction` 并透传错误。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    - 不要寻找 `$user->save()` 的等价动态行为：先判断是新建、完整更新还是局部补丁，再选择 `Create`、`Save`、`UpdateFields` 或 `UpdatePatch`。
    - TP5.1 的获取器、修改器和 `$data` 属性在 RiseGo 中没有运行时对应物；派生值写成模型上的普通方法或通过 DTO 组装。
    - TP5.1 的时间戳开关常见于模型属性；RiseGo 时间戳列名是 `orm.New` 的仓储选项，事务内重建仓储必须重复传入。
    - TP5.1 的关联常通过懒加载按需触发；RiseGo 默认用 `With*` 加 `Preload`，并禁止与自定义投影同时请求关系加载。
    - TP5.1 的 `delete(true)` 强制删除语义不能直接套用；RiseGo 的 `ForceDelete` 是显式仓库方法，仍遵守租户 fail-closed 和钩子契约。

## 常见错误与排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 构造仓储时 panic | 模型用了指针类型参数或含 `float` 字段 | 使用 `orm.New[T]`，金额改 `decimal.Decimal` |
| `Find` 返回零值之外还要判断 | 未处理未命中 | 用 `errors.Is(err, errs.ErrNotFound)` 分支处理 |
| PATCH 把字段清空了 | 请求缺键被当成零值写入 | 用 `orm.Optional[T]` + `orm.PatchOf` + `UpdatePatch` |
| 非可空列写 `null` 后报错 | 三态中的 `Null()` 落到非可空列 | 在请求校验层拒绝，或改为 `Some(zero)` |
| 关联字段始终为空 | 只声明关系但没有 `Preload` | 查询加 `Preload("字段")`；`WithAutoPreload` 默认关闭 |
| `Field` + `Preload` 报 `invalid_argument` | 投影缺少关系所需父键 | 改为完整模型查询，或拆成两步查询 |
| 旧表找不到时间戳列 | 未传 TP5.1 时间戳预设 | 每个 `orm.New` 传 `WithTP51Timestamps[T]()` |
| `After*` 钩子报错但数据已写 | 非事务调用下不会自动补偿 | 把写操作放进 `db.Transaction` 并返回错误 |

## 相关章节

[第 8 章 数据库](07-database.md) · [第 13 章 验证](13-validation.md) · [第 12 章 错误和日志](11-errors-logging.md) · [第 18 章 附录](18-appendix.md)
