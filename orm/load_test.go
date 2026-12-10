package orm_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/orm"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Post struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func TestLoadHasMany(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (pgx.Rows, error) {
		if !contains(sql, `("user_id" IN ($1,$2))`) {
			t.Fatalf("LoadHasMany 应按外键 IN 查询: %s", sql)
		}
		if !contains(sql, `"deleted_at" IS NULL`) {
			t.Fatalf("子查询应带软删除过滤: %s", sql)
		}
		return rowsOf(
			[]pgconn.FieldDescription{{Name: "id"}, {Name: "user_id"}, {Name: "title"}},
			[][]any{
				{int64(1), int64(100), "p1"},
				{int64(2), int64(100), "p2"},
				{int64(3), int64(200), "p3"},
			},
		), nil
	}}
	repo := orm.New[Post](fe)
	users := []User{{Username: "a"}, {Username: "b"}}
	users[0].ID = 100
	users[1].ID = 200

	grouped, err := orm.LoadHasMany[User, Post](context.Background(), repo, users, "ID", "user_id")
	if err != nil {
		t.Fatal(err)
	}
	if len(grouped[100]) != 2 || grouped[100][0].Title != "p1" {
		t.Fatalf("user 100 应有 2 篇: %+v", grouped[100])
	}
	if len(grouped[200]) != 1 || grouped[200][0].Title != "p3" {
		t.Fatalf("user 200 应有 1 篇: %+v", grouped[200])
	}
	if _, ok := grouped[300]; ok {
		t.Fatal("无子项的键不应出现")
	}
	// 空父集
	if m, err := orm.LoadHasMany[User, Post](context.Background(), repo, nil, "ID", "user_id"); err != nil || len(m) != 0 {
		t.Fatalf("空父集应返回空 map: %v %v", m, err)
	}
}
