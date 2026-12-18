package database_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

func buildTestSQL(t *testing.T, b *database.QueryBuilder) (string, []any) {
	t.Helper()
	sql, args, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return sql, args
}

func TestScopeWhereProtectedFromOr(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").
		Where("status", 1).
		WhereOr("status", 2).
		ScopeWhere("tenant_id", "t1").
		Where("amount", 10).
		Limit(5))
	want := `SELECT * FROM "orders" WHERE (("status" = ?) OR ("status" = ?) AND ("amount" = ?)) AND ("tenant_id" = ?) LIMIT 5`
	if sql != want {
		t.Fatalf("SQL 不符合期望:\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 4 || args[3] != "t1" || args[2] != 10 {
		t.Fatalf("参数顺序错误: %#v", args)
	}
	if strings.Contains(strings.ReplaceAll(sql, `("tenant_id" = ?)`, ""), "t1") {
		t.Fatal("租户值不应内联到 SQL")
	}
}

func TestScopeWhereOnlyAndMultiple(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1").Limit(2))
	want := `SELECT * FROM "orders" WHERE ("tenant_id" = ?) LIMIT 2`
	if sql != want {
		t.Fatalf("单作用域条件: got %s want %s", sql, want)
	}
	if len(args) != 1 || args[0] != "t1" {
		t.Fatalf("参数错误: %#v", args)
	}
	sql, args = buildTestSQL(t, database.NewQueryBuilder("orders").
		Where("status", 1).
		ScopeWhere("tenant_id", "t1").
		ScopeWhere("org_id", "o1").
		Limit(2))
	want = `SELECT * FROM "orders" WHERE ("status" = ?) AND ("tenant_id" = ?) AND ("org_id" = ?) LIMIT 2`
	if sql != want {
		t.Fatalf("多作用域条件: got %s want %s", sql, want)
	}
	if len(args) != 3 || args[1] != "t1" || args[2] != "o1" {
		t.Fatalf("参数错误: %#v", args)
	}
}

func TestScopeWhereUpdateDeleteCountAndClone(t *testing.T) {
	b := database.NewQueryBuilder("orders").Where("id", 7).ScopeWhere("tenant_id", "t1")
	fq := &fakeQuerier{}
	cl := b.Clone()
	cl.SetQuerierForTest(fq)
	if _, err := cl.Update(contextBG(), map[string]any{"status": 2}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	want := `UPDATE "orders" SET "status" = $1 WHERE ("id" = $2) AND ("tenant_id" = $3)`
	if len(fq.execSQL) != 1 || fq.execSQL[0] != want || len(fq.execArgs[0]) != 3 || fq.execArgs[0][2] != "t1" {
		t.Fatalf("Update SQL 错误: %v args=%#v", fq.execSQL, fq.execArgs)
	}
	fq2 := &fakeQuerier{}
	d := database.NewQueryBuilder("orders").Where("id", 7).ScopeWhere("tenant_id", "t1")
	d.SetQuerierForTest(fq2)
	if _, err := d.Delete(contextBG()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	want = `DELETE FROM "orders" WHERE ("id" = $1) AND ("tenant_id" = $2)`
	if len(fq2.execSQL) != 1 || fq2.execSQL[0] != want || len(fq2.execArgs[0]) != 2 || fq2.execArgs[0][1] != "t1" {
		t.Fatalf("Delete SQL 错误: %v args=%#v", fq2.execSQL, fq2.execArgs)
	}
	// Clone 深拷贝作用域条件：向副本追加条件不影响原构造器。
	cl = b.Clone()
	cl.Where("x", 1)
	if got, _ := buildTestSQL(t, b); got != `SELECT * FROM "orders" WHERE ("id" = ?) AND ("tenant_id" = ?) LIMIT 0` {
		t.Fatalf("Clone 修改污染原构造器: %s", got)
	}
	if got, _ := buildTestSQL(t, cl); !strings.Contains(got, `("x" = ?)`) || !strings.Contains(got, `("tenant_id" = ?)`) {
		t.Fatalf("Clone 应保留作用域条件: %s", got)
	}
	// 仅作用域条件不满足 requireWhere（写操作仍需显式业务条件）。
	defer func() {
		if recover() == nil {
			t.Fatal("仅 ScopeWhere 的 Update 应触发空条件守卫")
		}
	}()
	_, _ = database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1").Update(contextBG(), map[string]any{"status": 1})
}

func TestScopeWhereNilAndInvalidColumn(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").ScopeWhere("tenant_id", nil).Limit(1))
	if sql != `SELECT * FROM "orders" WHERE ("tenant_id" IS NULL) LIMIT 1` || len(args) != 0 {
		t.Fatalf("ScopeWhere nil 语义错误: %s %#v", sql, args)
	}
	if _, _, err := database.NewQueryBuilder("orders").ScopeWhere("bad-col", "t1").Limit(1).Build(); err == nil {
		t.Fatal("非法作用域列应报错")
	}
}
