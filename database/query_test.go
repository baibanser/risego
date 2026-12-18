package database_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

type Direction = database.Direction // 测试用别名

func build(t *testing.T, b *database.QueryBuilder) (string, []any) {
	t.Helper()
	sql, args, err := b.Build()
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	return toSQLForTest(sql), args
}

// toSQLForTest 与执行层一致地把 ? 改写为 $n，便于断言。
func toSQLForTest(sql string) string {
	n := 0
	out := make([]rune, 0, len(sql))
	for _, r := range sql {
		if r == '?' {
			n++
			out = append(out, []rune("$"+string(rune('0'+n%10)))...)
		} else {
			out = append(out, r)
		}
	}
	return string(out)
}

func TestWhereNilIsNull(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").Where("deleted_at", nil))
	if !strings.Contains(sql, `"deleted_at" IS NULL`) {
		t.Fatalf("val==nil 应生成 IS NULL: %s", sql)
	}
}

func TestWhereInEmptyFalseCondition(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("user").Where("status", 1).WhereIn("role"))
	if !strings.Contains(sql, "1=0") || len(args) != 1 {
		t.Fatalf("空 WhereIn 应生成恒假 1=0: %s args=%v", sql, args)
	}
}

func TestWhereNotInEmptyNoCondition(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").WhereNotIn("role"))
	if strings.Contains(sql, "NOT IN") {
		t.Fatalf("空 WhereNotIn 不应追加条件: %s", sql)
	}
}

func TestWhereOrConnector(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("user").Where("status", 1).WhereOr("vip", true))
	// 首条件无连接符；其后按声明顺序接 OR（TP whereOr 语义）
	if !strings.Contains(sql, `WHERE ("status" = $1) OR ("vip" = $2)`) {
		t.Fatalf("连接符顺序不符: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("args=%v", args)
	}
}

func TestFieldAndOrderByEnum(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").Field("id", "username").OrderBy("id", database.Desc))
	if !strings.Contains(sql, `SELECT "id", "username" FROM "user" ORDER BY "id" DESC`) {
		t.Fatalf("Field/OrderBy 不符: %s", sql)
	}
	// 非枚举方向：调用时即记录错误，Build 返回 invalid_argument
	_, _, err := database.NewQueryBuilder("user").OrderBy("id", Direction("desc字符串")).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("OrderBy 非枚举方向应报 invalid_argument: %v", err)
	}
}

func TestReservedWordQuoted(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").Where("id", 1))
	if !strings.Contains(sql, `FROM "user"`) {
		t.Fatalf("保留字表名应加引号: %s", sql)
	}
}

func TestLimitZeroInvalid(t *testing.T) {
	b := database.NewQueryBuilder("user").Limit(0)
	_, _, err := b.Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Limit(0) 应报 invalid_argument（ADR-005）: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("user").Limit(-1).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Limit(-1) 应报错: %v", err)
	}
}

func TestNoLimitOmitsClause(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").NoLimit())
	if strings.Contains(sql, "LIMIT") {
		t.Fatalf("NoLimit 不应带 LIMIT: %s", sql)
	}
}

func TestDefaultSafeLimitZero(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user"))
	if !strings.Contains(sql, "LIMIT 0") {
		t.Fatalf("未声明 Limit/Page/NoLimit 的读查询应默认 LIMIT 0: %s", sql)
	}
}

func TestPage(t *testing.T) {
	sql, _ := build(t, database.NewQueryBuilder("user").Page(3, 15))
	if !strings.Contains(sql, "LIMIT 15 OFFSET 30") {
		t.Fatalf("Page(3,15) 应生成 LIMIT 15 OFFSET 30: %s", sql)
	}
	if _, _, err := database.NewQueryBuilder("user").Page(0, 10).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("page<1 应报错")
	}
}

func TestIdentifierRejected(t *testing.T) {
	for _, bad := range []string{"id; DROP TABLE x", "id--", `id"`, "1id"} {
		_, _, err := database.NewQueryBuilder("user").Where(bad, 1).Build()
		if err == nil || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法标识符 %q 应报错，实际 %v", bad, err)
		}
	}
}

func TestUpdateDeleteRequireWhere(t *testing.T) {
	mustPanic := func(fn func()) {
		defer func() {
			if recover() == nil {
				t.Fatal("空条件写操作应 panic")
			}
		}()
		fn()
	}
	mustPanic(func() { _, _ = database.NewQueryBuilder("user").Delete(nilContext()) })
	mustPanic(func() { _, _ = database.NewQueryBuilder("user").Update(nilContext(), map[string]any{"a": 1}) })
}

func TestWhereBetweenReversed(t *testing.T) {
	_, _, err := database.NewQueryBuilder("user").WhereBetween("age", 30, 18).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("a>b 应报 invalid_argument: %v", err)
	}
}

func TestWhereRawStaticFragmentAllowed(t *testing.T) {
	sql, args, err := database.NewQueryBuilder("user").WhereRaw("age > 18").Build()
	if err != nil {
		t.Fatalf("WhereRaw 静态片段应允许无绑定参数: %v", err)
	}
	if len(args) != 0 || !strings.Contains(sql, "(age > 18)") {
		t.Fatalf("WhereRaw 静态片段输出不符: sql=%s args=%v", sql, args)
	}
}

func TestBuildSelectFull(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("user").
		Field("id", "username").
		Where("status", 1).
		WhereLike("username", "%tom%").
		WhereBetween("age", 18, 30).
		OrderBy("id", database.Desc).
		Limit(10))
	want := `SELECT "id", "username" FROM "user" WHERE ("status" = $1) AND ("username" LIKE $2) AND ("age" BETWEEN $3 AND $4) ORDER BY "id" DESC LIMIT 10`
	if sql != want {
		t.Fatalf("\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 4 {
		t.Fatalf("args=%v", args)
	}
}
