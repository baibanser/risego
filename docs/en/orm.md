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
list, _ := repo.Query(ctx).Where("status", 1).Limit(10).Get(ctx) // read scope required (default strict: Limit/Page/NoLimit or explicit NoLimit)
_ = repo.Create(ctx, &model.User{Username: "tom"}) // fills ID + timestamps
_ = repo.Delete(ctx, 100)       // soft delete via deleted_at
```

Soft delete filters are applied automatically; `Unscoped()` removes them.
Timestamps: default columns `created_at/updated_at/deleted_at`; for ThinkPHP-style legacy columns pass per-repository options
`orm.WithTimestampColumns[T]("create_time", "update_time")` and `orm.WithDeletedAtColumn[T]("delete_time")` to **every**
`orm.New` (no global config; also repeat on tx-bound/sub-repos). Schema migrations use `t.TimestampTZNow("create_time")`
and `t.TimestampTZ("delete_time").Nullable()`; `Column.Default("gen_random_uuid()")` quotes strings, so use `Raw`/dedicated helpers.

Relations: default is declarative `WithBelongsTo/WithHasOne/WithHasMany/WithManyToMany` + explicit `Preload("Field")`
(`WithAutoPreload` is opt-in off by default); `WithPreloader`/`Builder.With` is a separate named-preloader namespace;
`Load*` helpers are advanced/escape hatches.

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
