package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

func TestBuilderExtendedClausePassthrough(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	_, err := repo.Query(context.Background()).
		Where("status", 1).
		WhereGroup(func(g *database.QueryBuilder) { g.Where("id", 1).WhereOr("id", 2) }).
		Distinct("username").
		GroupBy("username").
		HavingRaw("COUNT(*) > ?", 1).
		ForUpdate().
		NoLimit().
		Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	sql := fe.querySQL[0]
	for _, want := range []string{
		`DISTINCT ON ("username")`,
		`(("id" = $2) OR ("id" = $3))`,
		`GROUP BY "username"`,
		`HAVING (COUNT(*) > $4)`,
		`FOR UPDATE`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("SQL 缺少 %q: %s", want, sql)
		}
	}
	// 其余透传方法覆盖（避免仅编译不覆盖）
	fe2 := &fakeExec{}
	_, _ = orm.New[User](fe2).Query(context.Background()).
		WhereOrGroup(func(g *database.QueryBuilder) { g.Where("id", 3) }).
		Having("status", 1).
		ForShare().
		NoLimit().
		Get(context.Background())
	sql2 := fe2.querySQL[0]
	for _, want := range []string{`OR (("id" = $1))`, `HAVING ("status" = $2)`, `FOR SHARE`} {
		if !strings.Contains(sql2, want) {
			t.Fatalf("第二组 SQL 缺少 %q: %s", want, sql2)
		}
	}
}
