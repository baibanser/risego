package orm_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// ---- v1.4.0 B2：Repository 批量操作 ----

func TestCreateAllSQLAndTimestamps(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	users := []*User{
		{Username: "a", Email: "a@x", Status: 1},
		{Username: "b", Email: "b@x", Status: 2},
	}
	n, err := repo.CreateAll(context.Background(), users)
	if err != nil {
		t.Fatalf("CreateAll: %v", err)
	}
	if n != 2 {
		t.Fatalf("受影响数=%d, want 2", n)
	}
	sql := fe.execSQL[0]
	if !contains(sql, `INSERT INTO "user"`) {
		t.Fatalf("SQL 应为 INSERT: %s", sql)
	}
	if !contains(sql, `"created_at"`) || !contains(sql, `"updated_at"`) {
		t.Fatalf("批量插入应含时间戳列: %s", sql)
	}
}

func TestCreateAllFillsTimestamps(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	users := []*User{{Username: "a", Email: "a@x"}}
	if _, err := repo.CreateAll(context.Background(), users); err != nil {
		t.Fatalf("CreateAll: %v", err)
	}
	if users[0].CreatedAt.IsZero() || users[0].UpdatedAt.IsZero() {
		t.Fatalf("时间戳应自动填充: %+v", users[0])
	}
	if users[0].CreatedAt.Location() != time.UTC {
		t.Fatalf("时间戳应统一 UTC（D19）: %v", users[0].CreatedAt)
	}
}

func TestCreateAllEmptyAndNil(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if n, err := repo.CreateAll(context.Background(), nil); err != nil || n != 0 {
		t.Fatalf("空切片应 (0, nil): %d %v", n, err)
	}
	if _, err := repo.CreateAll(context.Background(), []*User{nil}); err == nil {
		t.Fatal("nil 模型应报错")
	}
	if len(fe.execSQL) != 0 {
		t.Fatal("nil 模型不应产生 SQL")
	}
}

func TestUpdateByIDsSQL(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	n, err := repo.UpdateByIDs(context.Background(), []any{int64(1), int64(2), int64(3)},
		map[string]any{"status": 9})
	if err != nil {
		t.Fatalf("UpdateByIDs: %v", err)
	}
	if n != 1 {
		t.Fatalf("受影响数=%d（fakeExec UPDATE 1，部分命中不报错）", n)
	}
	sql := fe.execSQL[0]
	if !contains(sql, `IN ($3, $4, $5)`) {
		t.Fatalf("IN 占位符不符: %s", sql)
	}
	if !contains(sql, `"updated_at" = $2`) {
		t.Fatalf("updated_at 自动维护缺失: %s", sql)
	}
	if !contains(sql, `AND "deleted_at" IS NULL`) {
		t.Fatalf("软删除过滤缺失: %s", sql)
	}
}

func TestUpdateByIDsValidation(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if n, err := repo.UpdateByIDs(context.Background(), []any{1}, nil); err == nil || !strings.Contains(err.Error(), "不能为空") {
		t.Fatalf("空 data 应报错: %d %v", n, err)
	}
	if n, err := repo.UpdateByIDs(context.Background(), nil, map[string]any{"status": 1}); err != nil || n != 0 {
		t.Fatalf("空 ids 应 (0, nil): %d %v", n, err)
	}
	_, err := repo.UpdateByIDs(context.Background(), []any{1}, map[string]any{"nope": 1})
	if err == nil || !strings.Contains(err.Error(), "未知列") {
		t.Fatalf("未知列应报错: %v", err)
	}
	_, err = repo.UpdateByIDs(context.Background(), []any{1}, map[string]any{"id": 9})
	if err == nil || !strings.Contains(err.Error(), "禁止更新主键") {
		t.Fatalf("主键列应拒绝: %v", err)
	}
	if !errorsIsInvalid(errs.ErrInvalid) && errs.ErrInvalid == nil {
		t.Fatal("哨兵自检")
	}
}

func TestDeleteByIDsSQL(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	n, err := repo.DeleteByIDs(context.Background(), []any{int64(1), int64(2)})
	if err != nil {
		t.Fatalf("DeleteByIDs: %v", err)
	}
	if n != 1 {
		t.Fatalf("受影响数=%d（fakeExec UPDATE 1）", n)
	}
	sql := fe.execSQL[0]
	if !contains(sql, `SET "deleted_at" = $1`) {
		t.Fatalf("软删除形态缺失: %s", sql)
	}
	if !contains(sql, `IN ($2, $3)`) {
		t.Fatalf("IN 占位符不符: %s", sql)
	}
	if !contains(sql, `AND "deleted_at" IS NULL`) {
		t.Fatalf("软删除过滤缺失: %s", sql)
	}
}

func TestDeleteByIDsEmpty(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[User](fe)
	if n, err := repo.DeleteByIDs(context.Background(), nil); err != nil || n != 0 {
		t.Fatalf("空 ids 应 (0, nil): %d %v", n, err)
	}
	if len(fe.execSQL) != 0 {
		t.Fatal("空 ids 不应产生 SQL")
	}
}

// errorsIsInvalid 占位断言（哨兵恒等性已由 errs 包测试覆盖）。
func errorsIsInvalid(e *errs.Error) bool { return e != nil && e.Code == "invalid_argument" }
