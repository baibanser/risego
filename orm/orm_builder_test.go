package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// ---- v1.4.0 B1：Builder 透传补齐（docs/04 §5.3「同名同义」）----

func TestBuilderJoinSQL(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	_, err := repo.Query(context.Background()).
		Join("post", database.On("user.id", "=", "post.user_id")).
		LeftJoin("comment", database.On("user.id", "=", "comment.user_id")).
		Where("status", 1).
		NoLimit().
		Get(context.Background())
	if err != nil {
		t.Fatalf("Join 查询: %v", err)
	}
	sql := fe.querySQL[0]
	if !contains(sql, `JOIN "post" ON "user"."id" = "post"."user_id"`) {
		t.Fatalf("Join 子句缺失: %s", sql)
	}
	if !contains(sql, `LEFT JOIN "comment" ON "user"."id" = "comment"."user_id"`) {
		t.Fatalf("LeftJoin 子句缺失: %s", sql)
	}
	// Join 下软删除过滤仍生效
	if !contains(sql, `("deleted_at" IS NULL)`) {
		t.Fatalf("Join 下软删除过滤丢失: %s", sql)
	}
}

func TestBuilderJoinBadOnErrors(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	// ON 运算符白名单外 → Get 返回错误（构建期累积错误）
	_, err := repo.Query(context.Background()).
		Join("post", database.On("user.id", "~~", "post.user_id")).
		Get(context.Background())
	if err == nil {
		t.Fatal("ON 非法运算符应报错")
	}
}

func TestBuilderJSONPathSQL(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	_, err := repo.Query(context.Background()).
		WhereJSONPath("meta", "$.status", "=", "active").
		OrJSONContains("meta", []string{"a"}).
		WhereJSONKeyExists("meta", "level").
		NoLimit().
		Get(context.Background())
	if err != nil {
		t.Fatalf("JSON 查询: %v", err)
	}
	sql := fe.querySQL[0]
	if !contains(sql, `#>>`) {
		t.Fatalf("PG JSONPath 形态缺失: %s", sql)
	}
	if !contains(sql, "@>") {
		t.Fatalf("JSONContains 运算符缺失: %s", sql)
	}
	// op 白名单外 → 报错（沿袭 database 层校验）
	_, err = repo.Query(context.Background()).WhereJSONPath("meta", "$.x", "==", 1).Get(context.Background())
	if err == nil {
		t.Fatal("非法 op 应报错")
	}
}

func TestBuilderWhereRawStaticAndBound(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	// R-13/ADR-043：WhereRaw 无占位符静态片段允许空参数
	if _, err := repo.Query(context.Background()).WhereRaw("1=1").NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("WhereRaw 静态片段应允许空参数: %v", err)
	}
	if !contains(fe.querySQL[0], "(1=1)") {
		t.Fatalf("WhereRaw 静态片段 SQL 缺失: %s", fe.querySQL[0])
	}
	// 绑定参数正常
	if _, err := repo.Query(context.Background()).WhereRaw("age > ?", 18).NoLimit().Get(context.Background()); err != nil {
		t.Fatalf("WhereRaw 绑定参数: %v", err)
	}
	if !contains(fe.querySQL[1], "age > ") {
		t.Fatalf("WhereRaw SQL 缺失: %s", fe.querySQL[1])
	}
}

func TestBuilderOrVariantsSQL(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	_, err := repo.Query(context.Background()).
		Where("status", 1).
		WhereOrIn("id", 7, 8).
		WhereOrLike("username", "%li%").
		WhereOrBetween("age", 1, 9).
		NoLimit().
		Get(context.Background())
	if err != nil {
		t.Fatalf("Or 系查询: %v", err)
	}
	sql := fe.querySQL[0]
	for _, sub := range []string{"OR", `IN`, `LIKE`, `BETWEEN`} {
		if !strings.Contains(sql, sub) {
			t.Fatalf("Or 系子句缺失 %q: %s", sub, sql)
		}
	}
}

func TestBuilderUpsertPassthrough(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	n, err := repo.Query(context.Background()).Upsert(context.Background(),
		map[string]any{"username": "u1", "email": "e1"},
		[]string{"username"}, []string{"email"})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if n != 1 {
		t.Fatalf("Upsert 受影响数=%d（fakeExec UPDATE 1）", n)
	}
	if !contains(fe.execSQL[0], "ON CONFLICT") {
		t.Fatalf("Upsert SQL 缺失 ON CONFLICT: %s", fe.execSQL[0])
	}
}

func TestBuilderIncrementPassthrough(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if _, err := repo.Query(context.Background()).Where("id", 1).Increment(context.Background(), "status", 3); err != nil {
		t.Fatalf("Increment: %v", err)
	}
	if !contains(fe.execSQL[0], "status") {
		t.Fatalf("Increment SQL 缺失列: %s", fe.execSQL[0])
	}
}
