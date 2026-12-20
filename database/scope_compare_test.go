package database_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestScopeWhereCompareProtectedFromOr(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").
		Where("status", 1).
		WhereOr("status", 2).
		ScopeWhereCompare("deleted_at", "<>", nil).
		ScopeWhereCompare("id", ">", 10).
		Limit(5))
	want := `SELECT * FROM "orders" WHERE (("status" = ?) OR ("status" = ?)) AND ("deleted_at" IS NOT NULL) AND ("id" > ?) LIMIT 5`
	if sql != want {
		t.Fatalf("SQL 不符合期望:\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 3 || args[0] != 1 || args[1] != 2 || args[2] != 10 {
		t.Fatalf("参数顺序错误: %#v", args)
	}
}

func TestScopeWhereCompareOpsAndNil(t *testing.T) {
	cases := []struct {
		op   string
		val  any
		want string
		args int
	}{
		{"=", nil, `("deleted_at" IS NULL)`, 0},
		{"<>", nil, `("deleted_at" IS NOT NULL)`, 0},
		{"=", 7, `("id" = ?)`, 1},
		{"<>", 7, `("id" <> ?)`, 1},
		{">", 7, `("id" > ?)`, 1},
		{">=", 7, `("id" >= ?)`, 1},
		{"<", 7, `("id" < ?)`, 1},
		{"<=", 7, `("id" <= ?)`, 1},
	}
	for _, tc := range cases {
		col := "id"
		if tc.op == "=" && tc.val == nil || tc.op == "<>" && tc.val == nil {
			col = "deleted_at"
		}
		sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").ScopeWhereCompare(col, tc.op, tc.val).Limit(1))
		if !strings.Contains(sql, tc.want) || len(args) != tc.args {
			t.Fatalf("op=%q val=%v SQL=%s args=%#v", tc.op, tc.val, sql, args)
		}
	}
}

func TestScopeWhereCompareErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		col  string
		op   string
		val  any
	}{
		{"bad column", "bad-col", "=", 1},
		{"bad op", "id", "LIKE", 1},
		{"nil gt", "id", ">", nil},
		{"nil lt", "id", "<", nil},
		{"nil gte", "id", ">=", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := database.NewQueryBuilder("orders").
				ScopeWhereCompare(tc.col, tc.op, tc.val).Limit(1).Build()
			if !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("期望 invalid_argument，得到 %v", err)
			}
		})
	}
}

func TestScopeWhereCompareCloneIsolation(t *testing.T) {
	b := database.NewQueryBuilder("orders").Where("id", 7).ScopeWhereCompare("id", ">", 3)
	cl := b.Clone().ScopeWhereCompare("id", "<", 99)
	orig, args := buildTestSQL(t, b.Limit(1))
	if orig != `SELECT * FROM "orders" WHERE ("id" = ?) AND ("id" > ?) LIMIT 1` || len(args) != 2 {
		t.Fatalf("原构造器被 Clone 修改: %s %#v", orig, args)
	}
	cloneSQL, cargs := buildTestSQL(t, cl.Limit(1))
	if !strings.Contains(cloneSQL, `("id" < ?)`) || len(cargs) != 3 {
		t.Fatalf("Clone 应保留并追加 scope: %s %#v", cloneSQL, cargs)
	}
}
