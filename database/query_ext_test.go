package database_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// R-13：QueryBuilder 条件分组、DISTINCT/GROUP BY/HAVING、行锁与静态 WhereRaw。
func TestQueryBuilderGroupsAndExtendedClauses(t *testing.T) {
	sql, args, err := database.NewQueryBuilder("user").
		Where("a", 1).
		WhereGroup(func(g *database.QueryBuilder) {
			g.Where("b", 2).WhereOr("c", 3)
		}).
		WhereOrGroup(func(g *database.QueryBuilder) {
			g.WhereNull("d")
		}).
		NoLimit().
		Build()
	if err != nil {
		t.Fatalf("WhereGroup Build: %v", err)
	}
	want := `SELECT * FROM "user" WHERE ("a" = ?) AND (("b" = ?) OR ("c" = ?)) OR (("d" IS NULL))`
	if sql != want || len(args) != 3 {
		t.Fatalf("WhereGroup SQL不符:\n got: %s %v\nwant: %s", sql, args, want)
	}
	_, _, err = database.NewQueryBuilder("user").WhereGroup(nil).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("WhereGroup(nil) 应报 invalid_argument: %v", err)
	}
	// N-05：空分组不得静默忽略，必须 fail-fast 返回 invalid_argument。
	for _, b := range []*database.QueryBuilder{
		database.NewQueryBuilder("user").WhereGroup(func(*database.QueryBuilder) {}),
		database.NewQueryBuilder("user").WhereOrGroup(func(*database.QueryBuilder) {}),
	} {
		if _, _, err := b.Build(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("空 WhereGroup/WhereOrGroup 应报 invalid_argument: %v", err)
		}
	}
	_, _, err = database.NewQueryBuilder("user").WhereGroup(func(g *database.QueryBuilder) {
		g.Where("bad;col", 1)
	}).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("分组内非法列名应传播错误: %v", err)
	}

	sql, args, err = database.NewQueryBuilder("user").
		Field("status").
		Distinct("status").
		Where("active", true).
		GroupBy("status").
		HavingRaw("COUNT(*) > ?", 2).
		Having("status", 1).
		OrderBy("status", database.Asc).
		Limit(10).
		ForUpdate().
		Build()
	if err != nil {
		t.Fatalf("扩展子句 Build: %v", err)
	}
	want = `SELECT DISTINCT ON ("status") "status" FROM "user" WHERE ("active" = ?) GROUP BY "status" HAVING (COUNT(*) > ?) AND ("status" = ?) ORDER BY "status" ASC LIMIT 10 FOR UPDATE`
	if sql != want || len(args) != 3 || args[1] != 2 || args[2] != 1 {
		t.Fatalf("扩展子句 SQL不符:\n got: %s %v\nwant: %s", sql, args, want)
	}

	// placeholder 序号在分组/Having 间连续（SQL() 输出 PG $n）
	sql, args, err = database.NewQueryBuilder("user").
		WhereGroup(func(g *database.QueryBuilder) {
			g.Where("a", 1).WhereOr("b", 2)
		}).
		HavingRaw("COUNT(*) > ?", 2).
		GroupBy("id").
		ForShare().
		NoLimit().
		SQL()
	if err != nil {
		t.Fatalf("SQL() 构建失败: %v", err)
	}
	if !strings.Contains(sql, `(("a" = $1) OR ("b" = $2))`) ||
		!strings.Contains(sql, `HAVING (COUNT(*) > $3)`) ||
		!strings.HasSuffix(sql, " FOR SHARE") || len(args) != 3 {
		t.Fatalf("占位符/ForShare 不符: sql=%s args=%v", sql, args)
	}
	if sql, _, err := database.NewQueryBuilder("user").Distinct().NoLimit().Build(); err != nil || !strings.HasPrefix(sql, `SELECT DISTINCT * FROM "user"`) {
		t.Fatalf("Distinct() 输出不符: %s %v", sql, err)
	}
	if _, _, err := database.NewQueryBuilder("user").HavingRaw("COUNT(*) > ?").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("HavingRaw 占位符数量不匹配应报错: %v", err)
	}
	for _, fn := range []func() error{
		func() error { _, _, err := database.NewQueryBuilder("user").GroupBy("bad;col").Build(); return err },
		func() error { _, _, err := database.NewQueryBuilder("user").Distinct("bad;col").Build(); return err },
		func() error { _, _, err := database.NewQueryBuilder("user").Having("bad;col", 1).Build(); return err },
		func() error { _, _, err := database.NewQueryBuilder("user").WhereOrGroup(nil).Build(); return err },
	} {
		if err := fn(); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法参数应返回 invalid_argument: %v", err)
		}
	}
	sql, args, err = database.NewQueryBuilder("user").GroupBy("status").Having("status", nil).NoLimit().Build()
	if err != nil || !strings.Contains(sql, `HAVING ("status" IS NULL)`) || len(args) != 0 {
		t.Fatalf("Having NULL 输出不符: sql=%s args=%v err=%v", sql, args, err)
	}
}
