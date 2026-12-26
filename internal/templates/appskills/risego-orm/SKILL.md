# 泛型 ORM（应用开发）

适用版本：v2.1.0+（risego）

## 模块用途
单表业务模型优先用泛型仓储 `orm.New[T](exec, opts...)`。默认列名 `created_at`/`updated_at`/`deleted_at`，主键 `id`（`int64`）；`Find` 未命中返回 `errs.ErrNotFound`；软删除自动过滤。写入选型（默认路径总表 R5）：PUT 用 `UpdateFields`，PATCH 用 `orm.Optional`+`PatchOf`+`UpdatePatch`，快照差异列用 `UpdateChanged`，显式白名单 map 才用 `UpdateByID`。

## 正确 API

```go
package demo

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type User struct {
	orm.Model
	Name  string `db:"name" json:"name"`
	Email string `db:"email" json:"email"`
}

func (User) TableName() string { return "user" }

type UserPatchInput struct {
	Name  orm.Optional[string] `db:"name"`
	Email orm.Optional[string] `db:"email"`
}

func SaveFlows(ctx context.Context, db *database.DB) error {
	repo := orm.New[User](db)

	// 显式声明范围：分页查询（默认严格，不会误扫全表）。
	list, err := repo.Query(ctx).Where("name", "alice").Page(1, 20).Get(ctx)
	_ = list
	if err != nil {
		return err
	}

	// PATCH：Some 写值、Null 写 SQL NULL、未设置字段不更新。
	patch := UserPatchInput{Name: orm.Some("bob")}
	if _, err := repo.UpdatePatch(ctx, 1, orm.PatchOf[User](&patch)); err != nil {
		return err
	}

	// 事务内重绑同一仓储：WithExecutor 继承全部 RepositoryOption（无需重建漏配）。
	return db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		txRepo := repo.WithExecutor(tx)
		u, err := txRepo.Find(ctx, 1) // 未命中返回 errs.ErrNotFound
		if err != nil {
			return err
		}
		return txRepo.UpdateByID(ctx, u.ID, map[string]any{"email": "new@example.com"})
	})
}
```

TP5.1 时间戳列迁移项目：模型仍嵌 `orm.Model`（Go 字段不变），仓储加 `orm.WithTP51Timestamps[User]()`（或 `WithTimestampColumns`/`WithDeletedAtColumn` 单列覆盖），事务内用 `repo.WithExecutor(tx)`，关联子仓储未显式指定列名时会自动继承非默认列名；`rise make:resource` 对应 `--timestamps=tp51`。

软删除与写路径（ADR-099）：默认软删除位于受保护 scope，`WhereOr`/`Scope` 无法绕过，`Unscoped()` 保留租户；`Update`/`Delete` 携带 `Limit`/`OrderBy` 等读修饰会报 `invalid_argument`；`Create` 只补零值时间戳，`UpdateByID`/`UpdateByIDs` 的 `AfterUpdate` 读到已持久化的 `updated_at`。

v2.1.3 数据层治理（ADR-100）：模型 `*float32`/`*float64` 同样按 D18 拒绝；`CursorPaginate`/`Chunk` keyset 条件受保护且主键带表限定名；软删除/恢复刷新 `updated_at`；软删除部分唯一索引的 Upsert 使用 Builder.UpsertWithOptions 显式冲突谓词（docs/04 §5.8）。

v2.1.3 复审残余（ADR-101）：Join 下 `CursorPaginate`/`Chunk` 必须显式 `Field` 指定主表列（未显式选列 `invalid_argument`，避免 `SELECT *` 同名列覆盖主键与游标）；带钩子 `UpdateByIDs`/`DeleteByIDs` 对 UUID 大小写变体与 `[]byte` 主键入参按 SQL 语义归一匹配。

## 常见反例
- 嵌 `orm.Model` 同时重复声明 `ID`/`CreatedAt`（字段冲突/重复列）。
- 用 `float64` 做金额字段（D18 构造期拒绝；金额使用高精度十进制类型（如 `shopspring/decimal` 库的 Decimal））。
- PATCH 用 PUT 全量覆盖导致未提交字段被清空；或在 `UpdateByID` 直接传未经白名单过滤的原始请求 map。
- 事务内另起 `orm.New[User](tx)` 却漏传 `WithTP51Timestamps`/`WithUUIDPK` 等选项（改用 `repo.WithExecutor(tx)`）。
- 复用同一个 `Builder` 做分支：`base := repo.Query(ctx).Where(...)` 后再对 `base` 追加不同条件（`Builder` 原地可变且绑定首个 `ctx`/租户；分支请分别 `repo.Query(ctx)`，条件组合用 `orm.Scope[T]`，一次构建只终结一次）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/orm
