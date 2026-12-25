# 第 8 章 数据库

RiseGo 以 PostgreSQL 作为默认数据库后端，并把职责拆成两层：`database` 负责连接池、执行器、查询构建器、事务与迁移，`orm` 在 `database.Executor` 之上提供泛型仓储。v2.x 的默认值强调两件事：顶层读查询必须有明确行数边界；事务中的写操作必须显式使用闭包参数 `tx`。本章只讲数据库入口与事务边界，模型定义和写入策略放到第 9 章。

## 本章解决什么

- 从 ThinkPHP 5.1 的 `Db` 门面迁移到显式注入的 `*database.DB`。
- 用 `QueryBuilder` 写参数化查询，理解 `Limit`、`Page`、`NoLimit` 与严格查询边界。
- 用 `database.QueryAs[T]` 把原生 SQL 映射为强类型结果。
- 用 `db.Transaction` 组织多步写入，并在闭包内用 `tx` 重建执行器或仓储。
- 用 `schema.Builder` 和迁移命令管理 DDL，避免手写字符串拼接 SQL。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 连接配置 | `config/database.php` 中的连接数组 | `config/database.yaml` + `RISEGO_DATABASE_DSN` | 配置由 bootstrap 显式加载，没有全局门面 |
| 表查询入口 | `Db::name('user')` | `db.Table("user")` 或 `orm.New[T](db)` | 表名来自模型或显式字符串，值一律参数化 |
| 多行读取 | `->select()` | `Get(ctx)` / `Paginate(ctx, page, perPage)` | 顶层读默认严格，未声明范围构建期报错 |
| 条件构造 | `where`/`whereIn`/`whereOr` 链式数组 | `Where`/`WhereIn`/`WhereOr`/`WhereGroup` | RiseGo 的标识符与排序方向走白名单 |
| 原生与强类型 | `Db::query()` 返回数组 | `QueryAs[T]` / `Scan[T]` | 结果映射到 Go 结构体，不再靠数组下标 |
| 事务 | `Db::transaction(function () { ... })` | `db.Transaction(ctx, func(ctx, tx) error { ... })` | 闭包内只用 `tx`，不要用外层 `db` |
| 建表迁移 | `php think migrate:run` | `go run . migrate` + `schema.Builder` | 每个迁移有 Up + Down，执行包事务 |
| 数据层错误 | 异常或布尔失败 | `*errs.Error` + `errors.Is` | 常见码如 `invalid_argument`、`not_found`、`db.deadlock` |

TP5.1 侧的典型写法如下，迁移时不要把“门面隐式持有连接”的心智带过来：

```php
<?php
$users = Db::name('user')->where('status', 1)->limit(10)->select();
$total = Db::name('user')->where('status', 1)->count();
Db::transaction(function () use ($id) {
    Db::name('user')->where('id', $id)->update(['status' => 2]);
});
```

## RiseGo 用法

### 连接与配置

`minimal` 项目只生成 `config/database.yaml` 和最小 `.env.example`；启用数据库至少设置 `RISEGO_DATABASE_DSN`。连接池默认 `max_conns=20`、`min_conns=2`，也可写进 YAML，环境变量优先。

```yaml
# config/database.yaml
dsn: postgres://localhost/risego?sslmode=disable
max_conns: 20
min_conns: 2
```

在 bootstrap 中创建连接后，把 `*database.DB` 作为依赖显式传给服务层。开发环境建议开启事务守卫，便于尽早发现闭包内误用 `db` 的问题。

```go
package dbsetup

import (
	"context"
	"os"
	"time"

	"github.com/baibanser/risego/v2/database"
)

func OpenDB(ctx context.Context) (*database.DB, error) {
	pool, err := database.Open(ctx, database.Options{
		DSN:      os.Getenv("RISEGO_DATABASE_DSN"),
		MaxConns: 20,
		MinConns: 2,
	})
	if err != nil {
		return nil, err
	}
	db := database.New(pool,
		database.WithQueryTimeout(3*time.Second),
		database.WithDebugTxGuard(),
	)
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
```

`database.New` 还支持 `WithLogger`、`WithSlowQueryThreshold`、`WithMetrics` 等观测选项。`App.WithDB` 只用于就绪检查等框架内部用途，业务代码不要从 `Context.App()` 取数据库。

### 查询构建器与严格查询边界

`QueryBuilder` 的所有条件值都作为参数绑定；列名、表名与排序方向经过校验。`Field` 表示选列，不提供 TP 风格的 `Select` 别名。

```go
package dbquery

import (
	"context"

	"github.com/baibanser/risego/v2/database"
)

func QueryUsers(ctx context.Context, db *database.DB) ([]map[string]any, error) {
	return db.Table("user").
		Field("id", "username", "status").
		Where("status", 1).
		WhereIn("role", "admin", "staff").
		OrderBy("id", database.Desc).
		Limit(10).
		Get(ctx)
}
```

v2.x 默认严格：顶层读查询没有 `Limit`、`Page` 或 `NoLimit` 时，在构建阶段返回 `invalid_argument`，不会执行 SQL。`First`、`Value`、`Count`、`Paginate`、`CursorPaginate`、`Chunk` 以及显式 `NoLimit()` 放行；`Limit(0)` 和非法分页仍然报错。不要为了“先跑起来”全局关闭该约束。

```text
错误：invalid_argument
原因：顶层读查询未声明 Limit / Page / NoLimit，构建期已停止，未发送 SQL
修复：按业务选择 Limit(n)、Page(page, perPage) 或 NoLimit()
```

复杂报表可以使用原生 SQL，并通过 `database.QueryAs[T]` 或 `database.Scan[T]` 得到类型化结果。占位符仍使用 PostgreSQL 的 `$n`，不要拼接用户输入。

```go
package dbquery

import (
	"context"

	"github.com/baibanser/risego/v2/database"
)

type UserRow struct {
	ID       int64  `db:"id"`
	Username string `db:"username"`
}

func QueryTypedUsers(ctx context.Context, db *database.DB) ([]UserRow, error) {
	return database.QueryAs[UserRow](ctx, db,
		"SELECT id, username FROM user WHERE status = $1 LIMIT $2", 1, 10)
}
```

### 事务：显式传参，闭包内只用 tx

多表写入、库存或余额的读改写、业务写加 Outbox 投递都必须放进显式事务。`db.Transaction` 的闭包收到 `ctx` 与 `tx`；返回 error 回滚，panic 回滚后重抛，提交失败会返回给调用方。

```go
package dbtransaction

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type UserCredit struct {
	orm.Model
	UserID int64 `db:"user_id"`
	Points int64 `db:"points"`
}

func (UserCredit) TableName() string { return "user_credit" }

func TransferPoints(ctx context.Context, db *database.DB, fromID, toID, points int64) error {
	if points <= 0 {
		return errs.ErrInvalid
	}
	return db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := orm.New[UserCredit](tx) // 关键：用 tx 重建仓储
		from, err := repo.Query(ctx).Where("id", fromID).ForUpdate().First(ctx)
		if err != nil {
			return err
		}
		if from.Points < points {
			return errs.ErrConflict
		}
		if err := repo.UpdateByID(ctx, fromID, map[string]any{"points": from.Points - points}); err != nil {
			return err
		}
		to, err := repo.Query(ctx).Where("id", toID).ForUpdate().First(ctx)
		if err != nil {
			return err
		}
		return repo.UpdateByID(ctx, toID, map[string]any{"points": to.Points + points})
	})
}
```

行锁查询只在事务内有效：在非事务 `db.Table(...)` / `orm.New[T](db)` 上执行 `ForUpdate`/`ForShare` 会在构建/执行期返回 `invalid_argument`（ADR-094），不会再静默生成语句。闭包里继续引用外层 `db` 会绕过事务；启用 `database.WithDebugTxGuard()` 后这类误用在执行前 panic。嵌套事务使用 `SAVEPOINT`，但需要整事务重试的死锁或序列化冲突不能被内层捕获后吞掉。提交后事件可用 `tx.OnCommit`，关键持久任务必须用 `queue.DispatchTx` 与业务写同事务。

### Schema 与迁移

DDL 走 `schema.Builder`，不要手工拼接包含用户输入的 SQL。生成器生成的迁移会维护 `database/migrations/migrations.go` 标记区，并在 bootstrap 注入 `migrations.All()`。

```go
package migrationdemo

import "github.com/baibanser/risego/v2/schema"

func Up(s *schema.Builder) {
	s.Create("user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32)
		t.UniqueIndex("username").Where("deleted_at IS NULL")
		t.JSONB("profile").Nullable()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
}
```

常用命令如下；`migrate:fresh` 在生产环境会被拒绝，除非显式带 `--force`。

```bash
go run . migrate
go run . migrate:status
go run . migrate:rollback
rise make:migration
```

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    - TP5.1 的 `Db::name()` 是全局门面；RiseGo 由 bootstrap 创建 `*database.DB` 并显式注入，方便替换与测试。
    - TP5.1 常依赖隐式全表读取；RiseGo v2.x 顶层读未声明行数边界会在构建期失败，必须按场景写 `Limit`、`Page`、`NoLimit` 或使用自带范围的终结方法。
    - TP5.1 事务闭包依赖当前连接上下文；RiseGo 不通过 ctx 隐式传事务，必须用闭包参数 `tx` 重建仓储或执行器。
    - TP5.1 的 `limit(0)` 习惯不等价：RiseGo 中 `Limit(0)` 是非法参数；兼容逃生口只恢复 `LIMIT 0` 安全空集，不是无限读取。
    - TP5.1 的 `whereIn([])` 会生成 `IN ('')`；RiseGo 的空 `WhereIn` 生成恒假条件 `1=0`，迁移查询时要核对空集合语义。

## 常见错误与排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 读查询返回 `invalid_argument` 且没有 SQL | 未声明 `Limit`/`Page`/`NoLimit` | 按业务补行数边界，不要用 `Limit(0)` |
| 事务提交后数据仍是旧值 | 闭包内使用了外层 `db` | 全部改为 `tx.Table(...)` 或 `orm.New[T](tx)`；开启 `WithDebugTxGuard()` |
| `Update`/`Delete` 无条件 panic | 防全表误写保护触发 | 增加明确 `Where`；确需全表时显式调用 `AllowFullTable()` |
| `WhereRaw` 报占位符数量错误 | SQL 片段中的 `?` 与参数数量不一致 | 优先改用普通 `Where`；注释或字符串里的 `?` 不要当占位符 |
| 死锁或序列化冲突 | 并发写顺序不一致 | 使用 `db.WithRetry` 且仅重试幂等操作，统一加锁顺序 |
| 迁移执行到一半担心残留 | 迁移不在事务中 | 确认使用框架迁移入口；Up/Down 与 checksum 校验必须完整 |
| 类型化查询结果字段为零值 | `db` 标签或列名不匹配 | 检查结构体标签与 SELECT 列；未知列会被忽略 |

## 相关章节

- [第 9 章 模型](08-model.md)：仓储、字段类型、PATCH 三态与关联加载。
- [第 13 章 验证](13-validation.md)：请求数据进入数据库前的字段约束。
- [第 12 章 错误和日志](11-errors-logging.md)：`*errs.Error`、`errors.Is` 与日志字段。
- [第 15 章 命令行](15-cli.md)：迁移命令与生成器入口。
