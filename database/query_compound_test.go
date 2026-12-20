package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestCompoundQueryUnionAndOrderLimit(t *testing.T) {
	a := database.NewQueryBuilder("user").Field("id").Where("status", 1).NoLimit()
	b := database.NewQueryBuilder("admin").Field("id").Where("role", "super").NoLimit()
	if _, _, err := a.UnionAll(b).SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("复合查询顶层默认应严格: %v", err)
	}
	// 顶层逃生口继承首分支（ADR-086）：仅恢复 LIMIT 0，分支仍显式范围。
	aRelaxed := database.NewQueryBuilder("user").Field("id").Where("status", 1).NoLimit().WithoutRequireQueryLimit()
	c := aRelaxed.UnionAll(b)
	if c == nil {
		t.Fatal("UnionAll 返回 nil")
	}
	sql, args, err := c.SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	want := `(SELECT "id" FROM "user" WHERE ("status" = $1)) UNION ALL (SELECT "id" FROM "admin" WHERE ("role" = $2)) LIMIT 0`
	if sql != want || len(args) != 2 || args[0] != 1 || args[1] != "super" {
		t.Fatalf("UNION SQL 不符:\n got: %s %#v\nwant: %s", sql, args, want)
	}
	// Build 使用 ? 占位符
	bsql, bargs, err := c.Build()
	if err != nil || strings.Count(bsql, "?") != 2 || len(bargs) != 2 {
		t.Fatalf("UNION Build 不符: %s %#v err=%v", bsql, bargs, err)
	}
	// 顶层排序/分页
	sql, _, err = c.OrderBy("id", database.Desc).Limit(10).SQL()
	if err != nil || !strings.HasSuffix(sql, ` ORDER BY "id" DESC LIMIT 10`) {
		t.Fatalf("顶层 ORDER/LIMIT 不符: %s err=%v", sql, err)
	}
	sql, _, err = c.NoLimit().Page(2, 5).SQL()
	if err != nil || !strings.HasSuffix(sql, " LIMIT 5 OFFSET 5") {
		t.Fatalf("顶层 Page 不符: %s err=%v", sql, err)
	}
	// 追加 UNION 分支
	third := database.NewQueryBuilder("guest").Field("id").Where("kind", "g").NoLimit()
	sql, args, err = c.NoLimit().Union(third).SQL()
	if err != nil || !strings.Contains(sql, `) UNION (SELECT "id" FROM "guest"`) || len(args) != 3 {
		t.Fatalf("追加 UNION 分支不符: %s %#v err=%v", sql, args, err)
	}

	// 冻结：修改原分支不影响复合查询
	a.Where("status", 999)
	if again, _, _ := c.NoLimit().SQL(); strings.Contains(again, "999") {
		t.Fatalf("UNION 分支冻结失败: %s", again)
	}
}

func TestCompoundQueryValidation(t *testing.T) {
	a := database.NewQueryBuilder("a").Field("id").NoLimit()
	b := database.NewQueryBuilder("b").Field("id").NoLimit()
	if err := func() error { _, _, err := a.Union(nil).Build(); return err }(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Union(nil) 应报错: %v", err)
	}
	if err := func() error {
		_, _, err := database.NewQueryBuilder("a").Field("id").Union(b).Build()
		return err
	}(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("分支未声明行数应报错: %v", err)
	}
	locked := database.NewQueryBuilder("a").Field("id").NoLimit().ForUpdate()
	if err := func() error { _, _, err := a.Union(locked).Build(); return err }(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("分支行锁应报错: %v", err)
	}
	c := a.UnionAll(b)
	if _, _, err := c.OrderBy("bad;col", database.Asc).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法排序应报错: %v", err)
	}
	if _, _, err := c.OrderBy("id", database.Direction("SIDEWAYS")).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法方向应报错: %v", err)
	}
	if _, _, err := c.Limit(0).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 Limit 应报错: %v", err)
	}
	if _, _, err := c.Page(0, 10).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法 Page 应报错: %v", err)
	}
	if _, err := c.Get(context.Background()); err == nil {
		t.Fatal("无 executor 的 CompoundQuery.Get 应报错")
	}
}

func TestCompoundQueryExecution(t *testing.T) {
	fq := &fakeQuerier{}
	a := database.NewQueryBuilder("a").Field("id").Where("x", 1).NoLimit()
	a.SetQuerierForTest(fq)
	b := database.NewQueryBuilder("b").Field("id").Where("y", 2).NoLimit()
	c := a.Union(b).NoLimit()
	if _, err := c.Get(context.Background()); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(fq.querySQL) != 1 || !strings.Contains(fq.querySQL[0], "UNION") {
		t.Fatalf("CompoundQuery 执行 SQL 不符: %#v", fq.querySQL)
	}
}
