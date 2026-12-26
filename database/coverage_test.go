package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// v1.7.11：标识符引用/分层校验与 QueryBuilder 全量条件方法（覆盖率补全）。
func TestCoverQuoteAndBuilderVariants(t *testing.T) {
	if q, err := database.Quote("user"); err != nil || q != `"user"` {
		t.Fatalf("Quote: %q %v", q, err)
	}
	if _, err := database.Quote("bad-name"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法标识符应 invalid: %v", err)
	}
	if q, err := database.QuoteIdent("schema.table.col"); err != nil || q != `"schema"."table"."col"` {
		t.Fatalf("QuoteIdent 限定名: %q %v", q, err)
	}
	if _, err := database.QuoteIdent("a.b.c.d"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("超过 3 段应 invalid: %v", err)
	}
	if _, err := database.QuoteIdent("a.bad-name"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("限定名非法段应 invalid: %v", err)
	}

	b := database.NewQueryBuilder("user").
		Where("status", 1).
		WhereOr("vip", true).
		WhereIn("id", 1, 2).
		WhereNotIn("role", "x").
		WhereNull("deleted_at").
		WhereNotNull("email").
		WhereLike("name", "%a%").
		WhereBetween("age", "10", "20").
		WhereOrIn("id", 3, 4).
		WhereOrNotIn("status", 9).
		WhereOrNull("phone").
		WhereOrNotNull("addr").
		WhereOrLike("nick", "%z%").
		WhereOrBetween("score", int32(1), int64(5)).
		RightJoin("wallet", database.On("wallet.user_id", "=", "user.id")).
		WhereJSONContains("meta", map[string]any{"a": 1}).
		OrJSONContains("meta", "x").
		OrJSONPath("meta", "$.k", "!=", "v").
		WhereJSONKeyExists("meta", "k").
		Field("id").
		OrderBy("id", database.Desc).
		Page(2, 10)
	sql, _, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, want := range []string{
		`WHERE ("status" = ?)`, `OR ("vip" = ?)`, `"id" IN (?,?)`, `"role" NOT IN (?)`,
		`"deleted_at" IS NULL`, `"email" IS NOT NULL`, `"name" LIKE ?`, `"age" BETWEEN ? AND ?`,
		`OR ("id" IN (?,?))`, `OR ("status" NOT IN (?))`, `OR ("phone" IS NULL)`,
		`OR ("addr" IS NOT NULL)`, `OR ("nick" LIKE ?)`, `OR ("score" BETWEEN ? AND ?)`,
		`RIGHT JOIN "wallet"`, `#>> ?) != ?`, `@> ?`, `jsonb_exists("meta", ?)`,
		`SELECT "id" FROM "user"`, `ORDER BY "id" DESC`, `LIMIT 10 OFFSET 10`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("SQL 缺少 %q: %s", want, sql)
		}
	}

	// toFloat 类型矩阵：WhereBetween 数值/可解析字符串均能完成上界校验。
	for _, pair := range [][2]any{
		{int(2), int(10)}, {int32(2), int32(10)}, {int64(2), int64(10)},
		{float32(2), float32(10)}, {float64(2), float64(10)}, {"2", "10"},
	} {
		if _, _, err := database.NewQueryBuilder("user").WhereBetween("age", pair[0], pair[1]).NoLimit().SQL(); err != nil {
			t.Fatalf("WhereBetween(%T,%T) 不应报错: %v", pair[0], pair[1], err)
		}
	}
	// 非法/不可解析值交由数据库，构建期不误报；数值逆序仍拦截。
	if _, _, err := database.NewQueryBuilder("user").WhereBetween("age", "x", "y").NoLimit().SQL(); err != nil {
		t.Fatalf("非数值字符串不应构建期报错: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").WhereBetween("age", float32(5), float64(1)).NoLimit().SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("float 逆序应 invalid: %v", err)
	}
	// 空 OR-IN 不追加条件；非法 JSON path/op 报错。
	sqlOrEmpty, _ := build(t, database.NewQueryBuilder("user").WhereOrIn("id").WhereOrNotIn("id"))
	if !strings.Contains(sqlOrEmpty, "1=0") || strings.Contains(sqlOrEmpty, "NOT IN") {
		t.Fatalf("空 WhereOrIn 应生成 1=0，空 WhereOrNotIn 不应追加条件: %s", sqlOrEmpty)
	}
	if _, _, err := database.NewQueryBuilder("user").WhereJSONPath("meta", "bad", "=", 1).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 JSON path 应 invalid: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").WhereJSONPath("meta", "$.a", "==", 1).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 JSON op 应 invalid: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").Alias("bad-alias").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 Alias 应 invalid: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").Join("wallet").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 缺 ON 应 invalid: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").Join("bad-table", database.On("a", "=", "b")).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 非法表名应 invalid: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").Join("wallet", database.On("bad-col", "=", "b")).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Join 非法列名应 invalid: %v", err)
	}

	// b.err 已存在时各条件方法/连接方法提前返回（不继续累积/覆盖首个错误）。
	bad := database.NewQueryBuilder("user").Where("bad-col", 1)
	bad.Where("id", 1).WhereOr("id", 2).WhereIn("id", 1).WhereNotIn("id", 1).
		WhereNull("x").WhereNotNull("x").WhereLike("x", "%").WhereBetween("x", 1, 2).
		WhereOrIn("id", 1).WhereOrNotIn("id", 1).WhereOrNull("x").WhereOrNotNull("x").
		WhereOrLike("x", "%").WhereOrBetween("x", 1, 2).WhereJSONContains("x", 1).
		WhereJSONKeyExists("x", "k").WhereJSONPath("x", "$.a", "=", 1).
		OrJSONPath("x", "$.a", "=", 1).OrJSONContains("x", 1).
		Join("w", database.On("a", "=", "b")).LeftJoin("w", database.On("a", "=", "b")).RightJoin("w", database.On("a", "=", "b")).
		Alias("ok").Field("x").OrderBy("x", database.Asc)
	if _, _, err := bad.Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("首个错误应保留: %v", err)
	}
}

func TestCoverBuilderLimitsAndFullTable(t *testing.T) {
	if database.NewQueryBuilder("user").HasExplicitLimit() {
		t.Fatal("默认无显式限制")
	}
	if !database.NewQueryBuilder("user").Limit(5).HasExplicitLimit() {
		t.Fatal("Limit 应报告显式限制")
	}
	if !database.NewQueryBuilder("user").Page(1, 10).HasExplicitLimit() {
		t.Fatal("Page 应报告显式限制")
	}
	if !database.NewQueryBuilder("user").NoLimit().HasExplicitLimit() {
		t.Fatal("NoLimit 应报告显式限制")
	}
	// NoLimit 清除已有 Limit/Page 状态
	sql, _ := build(t, database.NewQueryBuilder("user").Limit(5).Page(2, 10).NoLimit())
	if strings.Contains(sql, "LIMIT") || strings.Contains(sql, "OFFSET") {
		t.Fatalf("NoLimit 应清除 Limit/Page: %s", sql)
	}
	// AllowFullTable 逃生口允许无 WHERE 写操作
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").AllowFullTable()
	b.SetQuerierForTest(fq)
	if n, err := b.Update(context.Background(), map[string]any{"x": 1}); err != nil || n != 1 {
		t.Fatalf("AllowFullTable Update: %d %v", n, err)
	}
	// 聚合函数空集走零值路径
	for name, call := range map[string]func() (int64, error){
		"Avg": func() (int64, error) {
			q := &fakeQuerier{}
			qb := database.NewQueryBuilder("t")
			qb.SetQuerierForTest(q)
			return database.Avg[int64](context.Background(), qb, "amount")
		},
		"Max": func() (int64, error) {
			q := &fakeQuerier{}
			qb := database.NewQueryBuilder("t")
			qb.SetQuerierForTest(q)
			return database.Max[int64](context.Background(), qb, "amount")
		},
		"Min": func() (int64, error) {
			q := &fakeQuerier{}
			qb := database.NewQueryBuilder("t")
			qb.SetQuerierForTest(q)
			return database.Min[int64](context.Background(), qb, "amount")
		},
	} {
		if v, err := call(); err != nil || v != 0 {
			t.Fatalf("%s 空集应零值: %d %v", name, v, err)
		}
	}
	// 聚合错误路径：构建错误与未绑定执行器
	if _, err := database.Sum[int64](context.Background(), database.NewQueryBuilder("t").Where("bad-col", 1), "amount"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("聚合构建错误应透传: %v", err)
	}
	if _, err := database.Sum[int64](context.Background(), database.NewQueryBuilder("t"), "amount"); err == nil {
		t.Fatal("未绑定执行器聚合应报错")
	}
}

// v1.7.11：WithRetry 的冲突/取消路径与 nil 连接池 DB 的安全边界。
func TestCoverWithRetryAndNilDB(t *testing.T) {
	db := database.New(nil)
	ctx := context.Background()
	attempts := 0
	if err := db.WithRetry(ctx, 3, func(context.Context) error {
		attempts++
		if attempts < 3 {
			return &pgconn.PgError{Code: "40001"}
		}
		return nil
	}); err != nil || attempts != 3 {
		t.Fatalf("序列化冲突应重试至成功: attempts=%d err=%v", attempts, err)
	}
	calls := 0
	sentinel := errors.New("non-retryable")
	if err := db.WithRetry(ctx, 3, func(context.Context) error { calls++; return sentinel }); !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("非序列化错误应立即返回: calls=%d err=%v", calls, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := db.WithRetry(cctx, 2, func(context.Context) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 ctx 应直接返回: %v", err)
	}
	// 首次执行后等待退避期间取消
	cctx2, cancel2 := context.WithCancel(ctx)
	err := db.WithRetry(cctx2, 2, func(context.Context) error {
		cancel2()
		return &pgconn.PgError{Code: "40P01"}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("退避等待被取消应返回 ctx.Err: %v", err)
	}

	if used, idle, max := db.PoolStats(); used != 0 || idle != 0 || max != 0 {
		t.Fatalf("nil pool PoolStats 应为零值: %d/%d/%d", used, idle, max)
	}
	if db.Pool() != nil || db.Logger() == nil {
		t.Fatal("nil DB Pool/Logger 访问异常")
	}
	if err := db.Ping(ctx); err == nil {
		t.Fatal("nil pool Ping 应报错")
	}
	if _, err := db.Query(ctx, "SELECT 1"); err == nil {
		t.Fatal("nil pool Query 应报错")
	}
	if _, err := db.Exec(ctx, "UPDATE t SET x=1"); err == nil {
		t.Fatal("nil pool Exec 应报错")
	}
	if _, err := db.Raw(ctx, "UPDATE t SET x=1"); err == nil {
		t.Fatal("nil pool Raw 应报错")
	}
	if _, err := db.QueryRaw(ctx, "SELECT 1"); err == nil {
		t.Fatal("nil pool QueryRaw 应报错")
	}
	if _, err := db.Table("t").NoLimit().Get(ctx); err == nil {
		t.Fatal("nil pool Table().Get 应报错")
	}
	if database.InTransaction(ctx) {
		t.Fatal("普通 ctx 不应处于事务")
	}
	db.Close()
}

// v1.7.11：真实 PG 路径覆盖连接获取/观测入口/查询超时 Rows.Close 与事务内标记。
func TestCoverDBRealPGPaths(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "cov_t" (id BIGSERIAL PRIMARY KEY, v BIGINT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecObserved(ctx, "cov_t", `INSERT INTO "cov_t" (v) VALUES ($1)`, 10); err != nil {
		t.Fatalf("ExecObserved: %v", err)
	}
	rows, err := db.QueryObserved(ctx, "cov_t", `SELECT v FROM "cov_t"`)
	if err != nil {
		t.Fatalf("QueryObserved: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("QueryObserved 应返回行")
	}
	if _, err := rows.Values(); err != nil {
		t.Fatal(err)
	}
	raw, err := db.QueryRaw(ctx, `SELECT v FROM "cov_t"`)
	if err != nil || len(raw) != 1 {
		t.Fatalf("QueryRaw: %v %v", raw, err)
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if n, err := conn.Exec(ctx, `UPDATE "cov_t" SET v = v + 1`); err != nil || n != 1 {
		t.Fatalf("Conn.Exec: n=%d err=%v", n, err)
	}
	conn.Release()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if used, idle, max := db.PoolStats(); max == 0 || used < 0 || idle < 0 {
		t.Fatalf("PoolStats 异常: %d/%d/%d", used, idle, max)
	}

	// 显式查询超时路径：Rows.Close 释放派生 ctx。
	timed := database.New(db.Pool(), database.WithQueryTimeout(30*time.Second))
	trows, err := timed.Query(ctx, `SELECT 1`)
	if err != nil {
		t.Fatalf("timed Query: %v", err)
	}
	trows.Close()

	// 事务内未导出观测入口与 InTransaction 标记。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if !database.InTransaction(ctx) {
			t.Fatal("事务回调 ctx 应报告 InTransaction=true")
		}
		if _, err := tx.ExecObserved(ctx, "cov_t", `UPDATE "cov_t" SET v = v + 1`); err != nil {
			return err
		}
		txrows, err := tx.QueryObserved(ctx, "cov_t", `SELECT v FROM "cov_t"`)
		if err != nil {
			return err
		}
		defer txrows.Close()
		for txrows.Next() {
		}
		return txrows.Err()
	}); err != nil {
		t.Fatalf("事务观测路径: %v", err)
	}
	// 聚合实值（Sum/Max/Min/Avg）走真实 PG 扫描。
	if v, err := database.Max[int64](ctx, db.Table("cov_t").NoLimit(), "v"); err != nil || v <= 0 {
		t.Fatalf("Max: %d %v", v, err)
	}
	if v, err := database.Min[int64](ctx, db.Table("cov_t").NoLimit(), "v"); err != nil || v <= 0 {
		t.Fatalf("Min: %d %v", v, err)
	}
	if v, err := database.Sum[int64](ctx, db.Table("cov_t").NoLimit(), "v"); err != nil || v <= 0 {
		t.Fatalf("Sum: %d %v", v, err)
	}
}
