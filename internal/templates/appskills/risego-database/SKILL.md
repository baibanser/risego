# QueryBuilder 与事务（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
原生表/跨表 SQL 用 `db.Table(...)` 或参数化 `Query/Exec`；多步写操作用显式 `db.Transaction(ctx, func(ctx, tx *database.Tx) error)`（D10）。**默认严格读取范围**（ADR-086）：顶层查询未显式声明 `Limit`/`Page`/`NoLimit` 时构建期返回 `invalid_argument`，不执行 SQL。框架为 PostgreSQL 单库（D07）。

## 正确 API

```go
package demo

import (
	"context"

	"github.com/baibanser/risego/v2/database"
)

func Transfer(ctx context.Context, db *database.DB) error {
	// 事务闭包内所有查询 MUST 使用 tx，而不是外层 db，确保同事务原子提交/回滚。
	return db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("accounts").Where("id", 1).Update(ctx, map[string]any{"status": 1}); err != nil {
			return err
		}
		rows, err := tx.Table("orders").Where("user_id", 100).Limit(20).Get(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		return nil
	})
}

func QueryBuilderPatterns(qb *database.QueryBuilder) (*database.QueryBuilder, error) {
	// 标识符白名单 + 参数化绑定；WhereIn 空切片恒假（安全空集）。
	q := qb.Where("status", 1).
		WhereIn("role", "admin", "editor").
		WhereNull("archived_at").
		OrderBy("id", database.Desc).
		Limit(50)
	if _, _, err := q.Build(); err != nil { // 仅离线拼 SQL 与参数，不执行
		return nil, err
	}
	return q, nil
}
```

注意：`Where` 签名为 `Where(column string, value any)`（默认等值 `=`）；不等条件请用参数化 `WhereRaw("age > ?", 18)` 或包内比较方法，不要照抄 TP 三参 `where('age', '>', 18)`（编译期类型报错）。

写路径与 JSONPath（ADR-099）：`Update`/`Delete`/`Increment`/`Decrement` 携带 `Limit`/`Page`/`OrderBy`/`Join`/`GroupBy` 等读修饰会返回 `invalid_argument`；`WhereJSONPath` 对数值/数字形态字符串按数值比较 JSON number、bool 按布尔、其他字符串按文本，需要文本字典序用 `WhereJSONTextPath`/`OrJSONTextPath`。

v2.1.3 数据层治理（ADR-100）：写路径列名必须单段、表名最多 `schema.table`；软删除部分唯一索引的 Upsert 使用 UpsertWithOptions 显式传入冲突谓词（docs/04 §5.8）；db.Raw/QueryRaw 在 WithTxGuard 下同样 panic，默认状态码按已知通用码统一。v2.1.3 复审残余（ADR-101）：普通 Upsert 的 42P10 自动谓词推断仅非事务执行器生效，事务内须显式使用 UpsertWithOptions+WithConflictWhere（否则直接返回带提示的 conflict/409）。

## 常见反例
- 事务闭包里误用外层 `db` 而非传入的 `tx`（写出事务边界，回滚不完整）。
- 省略 `Limit/Page/NoLimit` 期望全表扫描（默认返回 `invalid_argument`；确实需要全量才显式 `NoLimit()`）。
- 把 `WithoutRequireQueryLimit` 当成“取消行数限制”——它已标记 Deprecated，实际只恢复 `LIMIT 0` 空集。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/database
