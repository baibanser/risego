package orm_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

func TestBuilderSubqueryAndCTEPassthrough(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	paid := database.NewQueryBuilder("orders").Field("user_id").Where("status", "paid").NoLimit()
	_, err := repo.Query(context.Background()).
		WithCTE("paid_orders", paid).
		WhereInSubquery("id", paid).
		WhereExists(database.NewQueryBuilder("profile").WhereColumn("profile.user_id", "=", "user.id").NoLimit()).
		NoLimit().
		Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	sql := fe.querySQL[0]
	for _, want := range []string{
		`WITH "paid_orders" AS (SELECT "user_id" FROM "orders" WHERE ("status" = $1)) SELECT * FROM "user"`,
		`("id" IN (SELECT "user_id" FROM "orders" WHERE ("status" = $2)))`,
		`(EXISTS (SELECT * FROM "profile" WHERE ("profile"."user_id" = "user"."id")))`,
		`("deleted_at" IS NULL)`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("ORM 透传 SQL 缺少 %q: %s", want, sql)
		}
	}
}

func TestBuilderSubqueryAndCTEPassthroughErrors(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	ctx := context.Background()
	if _, err := repo.Query(ctx).WhereExists(nil).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("WhereExists(nil) 应 invalid_argument: %v", err)
	}
	if _, err := repo.Query(ctx).WhereNotInSubquery("id", database.NewQueryBuilder("orders").Where("x", 1)).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("无限定子查询应 invalid_argument: %v", err)
	}
	if _, err := repo.Query(ctx).WhereColumn("id", ";", "x").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("非法运算符应 invalid_argument: %v", err)
	}
	sub := database.NewQueryBuilder("orders").NoLimit()
	if _, err := repo.Query(ctx).WithCTE("dup", sub).WithCTE("dup", sub).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("重复 CTE 应 invalid_argument: %v", err)
	}
}
