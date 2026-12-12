# Database & ORM

PostgreSQL-first (pgx/v5). Transactions are **explicit** (D10): pass `*database.Tx`,
never via context.

## QueryBuilder

```text
users, err := db.Table("user").
	Field("id", "username").
	Where("status", 1).
	WhereIn("role", "admin", "staff").
	OrderBy("id", database.Desc).
	Limit(10).
	Get(ctx)
```

Safety: values always parameterized; identifiers whitelisted and quoted
(`"user"` works — reserved words are fine); `WhereIn` empty → `1=0`;
`Update/Delete` without conditions panic unless `AllowFullTable()`.

## Generic ORM

```text
repo := orm.New[model.User](db) // pass tx to run inside a transaction

u, err := repo.Find(ctx, 100)   // miss → errs.ErrNotFound
list, _ := repo.Query(ctx).Where("status", 1).Get(ctx)
_ = repo.Create(ctx, &model.User{Username: "tom"}) // fills ID + timestamps
_ = repo.Delete(ctx, 100)       // soft delete via deleted_at
```

Soft delete filters are applied automatically; `Unscoped()` removes them.
Timestamps: `created_at/updated_at` (override with `orm.WithTimestampColumns`).

## Pagination

```text
page, err := repo.Query(ctx).Where("status", 1).Paginate(ctx, page, 15)
page.Items; page.Total; page.LastPage()
```

## Transactions

```text
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	_, err := tx.Table("orders").Insert(ctx, orderMap)
	return err // error → rollback
})
```

## Migrations

`migrate.Migration` with `Up/Down` over `schema.Builder`; runner is
advisory-locked and transactional; destructive files need `_destructive`
suffix + `AllowDestructive()`.
