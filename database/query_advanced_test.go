package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestSubqueryConditionsAndPlaceholderOrder(t *testing.T) {
	sub := database.NewQueryBuilder("orders").Field("user_id").Where("status", "paid").NoLimit()
	existsSub := database.NewQueryBuilder("profile").
		WhereColumn("profile.user_id", "=", "user.id").
		Where("profile.active", true).
		NoLimit()
	notIn := database.NewQueryBuilder("blocked").Field("user_id").Where("reason", "spam").NoLimit()
	b := database.NewQueryBuilder("user").
		Where("active", true).
		WhereInSubquery("id", sub).
		WhereNotInSubquery("id", notIn).
		WhereExists(existsSub).
		NoLimit()

	sql, args, err := b.SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	want := `SELECT * FROM "user" WHERE ("active" = $1) AND ("id" IN (SELECT "user_id" FROM "orders" WHERE ("status" = $2))) AND ("id" NOT IN (SELECT "user_id" FROM "blocked" WHERE ("reason" = $3))) AND (EXISTS (SELECT * FROM "profile" WHERE ("profile"."user_id" = "user"."id") AND ("profile"."active" = $4)))`
	if sql != want {
		t.Fatalf("子查询 SQL 不符:\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 4 || args[0] != true || args[1] != "paid" || args[2] != "spam" || args[3] != true {
		t.Fatalf("参数顺序不符: %#v", args)
	}

	bsql, bargs, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if strings.Contains(bsql, "$") || strings.Count(bsql, "?") != 4 || len(bargs) != 4 {
		t.Fatalf("Build 通用占位符不符: %s %#v", bsql, bargs)
	}

	// 修改子构建器不影响已冻结父查询
	sub.Where("status", "refunded")
	if again, _, _ := b.SQL(); again != want {
		t.Fatalf("子查询冻结失败:\n%s", again)
	}

	// WhereNotExists 与 OR 分组
	orSQL, _, err := database.NewQueryBuilder("user").
		WhereOrGroup(func(g *database.QueryBuilder) {
			g.Where("id", 1).WhereNotExists(database.NewQueryBuilder("ban").WhereColumn("ban.user_id", "=", "user.id").NoLimit())
		}).
		NoLimit().
		SQL()
	if err != nil || !strings.Contains(orSQL, `(("id" = $1) AND (NOT EXISTS (SELECT * FROM "ban" WHERE ("ban"."user_id" = "user"."id"))))`) {
		t.Fatalf("WhereOrGroup + WhereNotExists SQL 不符: %s err=%v", orSQL, err)
	}
}

func TestSubqueryConditionValidation(t *testing.T) {
	noLimit := database.NewQueryBuilder("orders").Where("status", 1)
	withLock := database.NewQueryBuilder("orders").NoLimit().ForUpdate()
	cases := []struct {
		name string
		fn   func() *database.QueryBuilder
	}{
		{"nil-sub", func() *database.QueryBuilder { return database.NewQueryBuilder("u").WhereInSubquery("id", nil) }},
		{"unlimited-sub", func() *database.QueryBuilder { return database.NewQueryBuilder("u").WhereInSubquery("id", noLimit) }},
		{"lock-sub", func() *database.QueryBuilder { return database.NewQueryBuilder("u").WhereExists(withLock) }},
		{"bad-col", func() *database.QueryBuilder {
			return database.NewQueryBuilder("u").WhereInSubquery("bad;col", noLimit.NoLimit())
		}},
		{"bad-op", func() *database.QueryBuilder { return database.NewQueryBuilder("u").WhereColumn("a", ";", "b") }},
		{"self", func() *database.QueryBuilder {
			b := database.NewQueryBuilder("u").NoLimit()
			return b.WhereExists(b)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.fn().Build(); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("应返回 invalid_argument: %v", err)
			}
		})
	}
	// 非法的子构建器错误应传播
	badSub := database.NewQueryBuilder("orders").Where("bad;col", 1).NoLimit()
	if _, _, err := database.NewQueryBuilder("u").WhereExists(badSub).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("子查询错误应传播: %v", err)
	}
}

func TestCTEOrderedRenderAndValidation(t *testing.T) {
	cte1 := database.NewQueryBuilder("orders").Field("user_id").Where("status", "paid").NoLimit()
	cte2 := database.NewQueryBuilder("refunds").Field("user_id").Where("amount_gte", 100).NoLimit()
	b := database.NewQueryBuilder("paid_user").
		Field("user_id").
		Where("id", 7).
		With("paid_user", cte1).
		With("refund_user", cte2).
		NoLimit()
	sql, args, err := b.SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	want := `WITH "paid_user" AS (SELECT "user_id" FROM "orders" WHERE ("status" = $1)), "refund_user" AS (SELECT "user_id" FROM "refunds" WHERE ("amount_gte" = $2)) SELECT "user_id" FROM "paid_user" WHERE ("id" = $3)`
	if sql != want {
		t.Fatalf("CTE SQL 不符:\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 3 || args[0] != "paid" || args[1] != 100 || args[2] != 7 {
		t.Fatalf("CTE 参数顺序应按 SQL 文本顺序: %#v", args)
	}

	// 顶层默认严格（ADR-086）；仅显式逃生口恢复 LIMIT 0
	if _, _, err := database.NewQueryBuilder("paid_user").With("paid_user", cte1).SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("顶层默认应要求显式范围: %v", err)
	}
	if topSQL, _, err := database.NewQueryBuilder("paid_user").WithoutRequireQueryLimit().With("paid_user", cte1).SQL(); err != nil || !strings.HasSuffix(topSQL, " LIMIT 0") {
		t.Fatalf("逃生口顶层 LIMIT 0 不符: %s err=%v", topSQL, err)
	}

	// CTE + Clone 隔离
	cp := b.Clone()
	cp.Where("extra", 1)
	if orig, _, _ := b.SQL(); orig != want {
		t.Fatalf("Clone 修改污染原查询: %s", orig)
	}
	// Clone 深拷贝嵌套分组
	grp := database.NewQueryBuilder("u").WhereGroup(func(g *database.QueryBuilder) { g.Where("a", 1) }).NoLimit()
	gcp := grp.Clone()
	// 修改 Clone 的内部条件（通过现有 API 追加新条件）不应改原 SQL
	gcp.Where("b", 2)
	if og, _, _ := grp.SQL(); strings.Contains(og, `"b"`) {
		t.Fatalf("分组 Clone 互相污染: %s", og)
	}

	// 非法 CTE 输入
	for _, fn := range []func() *database.QueryBuilder{
		func() *database.QueryBuilder { return database.NewQueryBuilder("m").With("x", nil) },
		func() *database.QueryBuilder {
			return database.NewQueryBuilder("m").With("x", database.NewQueryBuilder("s").Where("a", 1))
		},
		func() *database.QueryBuilder {
			sub := database.NewQueryBuilder("s").NoLimit()
			return database.NewQueryBuilder("m").With("x", sub).With("x", sub)
		},
		func() *database.QueryBuilder { return database.NewQueryBuilder("m").With("bad-name", cte1) },
	} {
		if _, _, err := fn().Build(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法 CTE 应 invalid_argument: %v", err)
		}
	}
}

func TestCTEUnsupportedWriteAndAggregate(t *testing.T) {
	cte := database.NewQueryBuilder("orders").NoLimit()
	b := database.NewQueryBuilder("user").With("c", cte).Where("id", 1)
	if _, err := b.Update(context.Background(), map[string]any{"status": 2}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Update 应拒绝: %v", err)
	}
	if _, err := b.Delete(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Delete 应拒绝: %v", err)
	}
	if _, err := b.Insert(context.Background(), map[string]any{"id": 1}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Insert 应拒绝: %v", err)
	}
	if _, err := b.InsertAll(context.Background(), []map[string]any{{"id": 1}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE InsertAll 应拒绝: %v", err)
	}
	if _, err := b.Upsert(context.Background(), map[string]any{"id": 1}, []string{"id"}, nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Upsert 应拒绝: %v", err)
	}
	if _, err := b.Increment(context.Background(), "n", 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Increment 应拒绝: %v", err)
	}
	if _, err := b.Count(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Count 应拒绝: %v", err)
	}
	if _, err := database.Sum[int64](context.Background(), b, "id"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CTE Sum 应拒绝: %v", err)
	}
}

// Update WHERE 中带子查询时 SET 参数与子查询参数连续编号。
func TestWriteWithSubqueryPlaceholderContinuity(t *testing.T) {
	sub := database.NewQueryBuilder("orders").Field("user_id").Where("status", "paid").NoLimit()
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").
		WhereInSubquery("id", sub).
		Where("active", true)
	b.SetQuerierForTest(fq)
	if _, err := b.Update(context.Background(), map[string]any{"status": 2}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	want := `UPDATE "user" SET "status" = $1 WHERE ("id" IN (SELECT "user_id" FROM "orders" WHERE ("status" = $2))) AND ("active" = $3)`
	if fq.execSQL[0] != want {
		t.Fatalf("占位符连续编号不符:\n got: %s\nwant: %s", fq.execSQL[0], want)
	}
	if len(fq.execArgs[0]) != 3 || fq.execArgs[0][0] != 2 || fq.execArgs[0][1] != "paid" || fq.execArgs[0][2] != true {
		t.Fatalf("参数顺序不符: %#v", fq.execArgs[0])
	}
}

func TestWhereRawNestedPlaceholderAndStatic(t *testing.T) {
	sub := database.NewQueryBuilder("orders").
		WhereRaw("note = '?' AND total > ? -- ? comment", 10).
		NoLimit()
	sql, args, err := database.NewQueryBuilder("user").WhereExists(sub).NoLimit().SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	if !strings.Contains(sql, `(note = '?' AND total > $1 -- ? comment)`) || len(args) != 1 || args[0] != 10 {
		t.Fatalf("raw 占位符在子查询中渲染不符: sql=%s args=%#v", sql, args)
	}
}
