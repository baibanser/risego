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

type bareModel struct {
	ID   int64  `db:"id"`
	Name string `db:"name"`
}

func (bareModel) TableName() string { return "bare_model" }

// P2-01：系统维护列禁止通过 UpdateByID/UpdateByIDs 传入；SET 列按确定顺序生成。
func TestUpdateByIDSystemColumnsAndOrder(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if err := repo.UpdateByID(context.Background(), 1, map[string]any{"status": 2, "username": "x"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	sql := fe.execSQL[0]
	if !strings.Contains(sql, `"status" = $1, "username" = $2, "updated_at" = $3`) {
		t.Fatalf("SET 列序不稳定: %s", sql)
	}
	for _, col := range []string{"updated_at", "created_at"} {
		err := repo.UpdateByID(context.Background(), 1, map[string]any{col: "x"})
		if !errors.Is(err, errs.ErrInvalid) || !strings.Contains(err.Error(), "禁止更新") {
			t.Fatalf("UpdateByID 传入 %s 应 invalid_argument: %v", col, err)
		}
		if _, err := repo.UpdateByIDs(context.Background(), []any{1}, map[string]any{col: "x"}); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("UpdateByIDs 传入 %s 应 invalid_argument: %v", col, err)
		}
	}
}

// P2-02：无时间戳/软删除字段的模型不再生成不存在列的条件；显式覆盖缺字段构造期报错。
func TestBareModelNoPhantomColumns(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{}
	repo := orm.New[bareModel](fe)
	if _, err := repo.Query(ctx).Where("name", "a").NoLimit().Get(ctx); err != nil {
		t.Fatal(err)
	}
	q := fe.querySQL[0]
	if strings.Contains(q, "deleted_at") || strings.Contains(q, "created_at") || strings.Contains(q, "updated_at") {
		t.Fatalf("裸模型不应生成时间戳/软删除列: %s", q)
	}
	if err := repo.UpdateByID(ctx, 1, map[string]any{"name": "b"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fe.execSQL[0], "updated_at") {
		t.Fatalf("裸模型 UPDATE 不应带 updated_at: %s", fe.execSQL[0])
	}
	if err := repo.Delete(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(fe.execSQL[1], "DELETE FROM") {
		t.Fatalf("裸模型 Delete 应物理删除: %s", fe.execSQL[1])
	}
	msg := metaPanicMsg(t, func() {
		_ = orm.New[bareModel](&fakeExec{}, orm.WithTimestampColumns[bareModel]("c_missing", "u_missing"))
	})
	if !strings.Contains(msg, "created") || !strings.Contains(msg, "无对应") {
		t.Fatalf("覆盖缺字段应构造期报错: %q", msg)
	}
	msg2 := metaPanicMsg(t, func() {
		_ = orm.New[bareModel](&fakeExec{}, orm.WithDeletedAtColumn[bareModel]("d_missing"))
	})
	if !strings.Contains(msg2, "deleted") || !strings.Contains(msg2, "无对应") {
		t.Fatalf("软删除覆盖缺字段应构造期报错: %q", msg2)
	}
}

// P2-03：关联加载父字段不存在/类型错误返回 invalid_argument 而非 panic。
func TestLoadHasManyInvalidParentField(t *testing.T) {
	ctx := context.Background()
	repo := orm.New[Post](&fakeExec{})
	users := []User{{Username: "a"}}
	for _, field := range []string{"MissingField", "Username"} {
		_, err := orm.LoadHasMany[User, Post](ctx, repo, users, field, "user_id")
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("parentField=%s 应 invalid_argument: %v", field, err)
		}
	}
	// string 键变体同样不 panic
	_, err := orm.LoadHasManyStr[User, Post](ctx, repo, users, "MissingField", "user_id")
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("LoadHasManyStr 缺失字段应 invalid_argument: %v", err)
	}
}

// P3-2：CursorPaginate 克隆带 Page/Limit 状态的 Builder 时不生成重复 LIMIT/OFFSET。
func TestCursorPaginateIgnoresPriorPagination(t *testing.T) {
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username", "email", "status", "created_at", "updated_at", "deleted_at"}, nil), nil
	}}
	repo := orm.New[User](fe)
	if _, err := repo.Query(context.Background()).Page(2, 10).Where("status", 1).CursorPaginate(context.Background(), "", 5); err != nil {
		t.Fatalf("CursorPaginate: %v", err)
	}
	q := fe.querySQL[0]
	if strings.Count(strings.ToUpper(q), "LIMIT") != 1 || strings.Contains(strings.ToUpper(q), "OFFSET") {
		t.Fatalf("游标分页 SQL 不应继承 Page/Limit 状态: %s", q)
	}
	if !strings.Contains(q, "LIMIT 6") {
		t.Fatalf("游标分页应使用 LIMIT 6（n+1）: %s", q)
	}
}
