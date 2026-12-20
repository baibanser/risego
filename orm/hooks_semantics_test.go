package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// hookSemUser 独立表模型：After Hook 失败语义锁定（ADR-037）。
type hookSemUser struct {
	orm.Model
	Name string `db:"name"`
}

func (hookSemUser) TableName() string { return "orm_hook_sem" }

func setupHookSemDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_hook_sem" (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return ctx, db
}

// 非事务调用下 After 钩子返回错误：SQL 已执行，错误原样返回但写入已生效
// （文档 04 §5.4 / ADR-037）。覆盖 Create / Save 更新 / Delete / Restore。
func TestAfterHookErrorOutsideTxPersistsWrite(t *testing.T) {
	ctx, db := setupHookSemDB(t)

	hookErrCreate := errs.NewError("hook_after_create", "AfterCreate 失败")
	hookErrUpdate := errs.NewError("hook_after_update", "AfterUpdate 失败")
	hookErrDelete := errs.NewError("hook_after_delete", "AfterDelete 失败")
	hookErrRestore := errs.NewError("hook_after_restore", "AfterRestore 失败")

	h := &orm.Hooks[hookSemUser]{}
	h.AfterCreate(func(context.Context, *hookSemUser) error { return hookErrCreate })
	h.AfterUpdate(func(context.Context, *hookSemUser) error { return hookErrUpdate })
	h.AfterDelete(func(context.Context, *hookSemUser) error { return hookErrDelete })
	h.AfterRestore(func(context.Context, *hookSemUser) error { return hookErrRestore })
	repo := orm.New[hookSemUser](db, orm.WithHooks(h))

	u := &hookSemUser{Name: "alice"}
	if err := repo.Create(ctx, u); !errors.Is(err, hookErrCreate) {
		t.Fatalf("Create 应原样返回 AfterCreate 错误: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("Create 应已回填主键")
	}
	found, err := repo.Find(ctx, u.ID)
	if err != nil || found.Name != "alice" {
		t.Fatalf("非事务 AfterCreate 失败后写入应已生效: %v %+v", err, found)
	}

	found.Name = "alice2"
	if err := repo.Save(ctx, found); !errors.Is(err, hookErrUpdate) {
		t.Fatalf("Save 应原样返回 AfterUpdate 错误: %v", err)
	}
	found, err = repo.Find(ctx, u.ID)
	if err != nil || found.Name != "alice2" {
		t.Fatalf("非事务 AfterUpdate 失败后更新应已生效: %v %+v", err, found)
	}

	if err := repo.Delete(ctx, u.ID); !errors.Is(err, hookErrDelete) {
		t.Fatalf("Delete 应原样返回 AfterDelete 错误: %v", err)
	}
	deleted, err := repo.Query(ctx).Unscoped().Where("id", u.ID).First(ctx)
	if err != nil || deleted.DeletedAt == nil {
		t.Fatalf("非事务 AfterDelete 失败后软删除应已生效: %v %+v", err, deleted)
	}

	if err := repo.Restore(ctx, u.ID); !errors.Is(err, hookErrRestore) {
		t.Fatalf("Restore 应原样返回 AfterRestore 错误: %v", err)
	}
	restored, err := repo.Find(ctx, u.ID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("非事务 AfterRestore 失败后恢复应已生效: %v %+v", err, restored)
	}
}

// 显式事务内调用并透传 After 钩子错误：随事务回滚，写入不落库。
func TestAfterHookErrorInsideTxPropagatedRollsBack(t *testing.T) {
	ctx, db := setupHookSemDB(t)

	hookErrCreate := errs.NewError("hook_after_create_tx", "AfterCreate 事务失败")
	h := &orm.Hooks[hookSemUser]{}
	h.AfterCreate(func(context.Context, *hookSemUser) error { return hookErrCreate })

	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := orm.New[hookSemUser](tx, orm.WithHooks(h))
		return repo.Create(ctx, &hookSemUser{Name: "tx-alice"})
	})
	if !errors.Is(err, hookErrCreate) {
		t.Fatalf("事务应返回 AfterCreate 错误: %v", err)
	}
	rows, err := db.Table("orm_hook_sem").Where("name", "tx-alice").Field("id").NoLimit().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("事务透传 After 钩子错误后应回滚，实际残留: %v", rows)
	}

	// 事务内正常创建（钩子无错）应提交成功，作对照组。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := orm.New[hookSemUser](tx)
		return repo.Create(ctx, &hookSemUser{Name: "tx-ok"})
	}); err != nil {
		t.Fatalf("事务正常创建失败: %v", err)
	}
	rows, err = db.Table("orm_hook_sem").Where("name", "tx-ok").Field("id").NoLimit().Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("事务正常创建应提交: %v %v", err, rows)
	}
}

// 同一类 After 钩子首个返回 error 后，后续钩子不再执行（文档 04 §5.4 / ADR-037）。
func TestAfterHookFirstErrorStopsSubsequentHooks(t *testing.T) {
	ctx := context.Background()
	hookErr := errs.NewError("hook_after_stop", "首个 After 钩子失败")
	calls := 0
	h := &orm.Hooks[User]{}
	h.AfterCreate(func(context.Context, *User) error { calls++; return hookErr })
	h.AfterCreate(func(context.Context, *User) error { calls++; return nil })

	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id"}, [][]any{{int64(7)}}), nil
	}}
	repo := orm.New[User](fe, orm.WithHooks(h))
	if err := repo.Create(ctx, &User{Username: "stop"}); !errors.Is(err, hookErr) {
		t.Fatalf("应返回首个 AfterCreate 错误: %v", err)
	}
	if calls != 1 {
		t.Fatalf("首个 After 钩子失败后不应执行后续钩子，实际调用 %d 次", calls)
	}
}

// v1.7.15（ADR-038）：UpdateByID 在注册钩子时触发 BeforeUpdate/AfterUpdate
// （先读取目标行；不存在的行返回 ErrNotFound 且不触发钩子）。
func TestUpdateByIDTriggersHooks(t *testing.T) {
	ctx := context.Background()
	calls := 0
	h := &orm.Hooks[User]{}
	h.BeforeUpdate(func(context.Context, *User) error { calls++; return nil })
	h.AfterUpdate(func(context.Context, *User) error { calls++; return nil })
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username"}, [][]any{{int64(5), "alice"}}), nil
	}}
	repo := orm.New[User](fe, orm.WithHooks(h))
	if err := repo.UpdateByID(ctx, 5, map[string]any{"status": 1}); err != nil {
		t.Fatalf("UpdateByID 失败: %v", err)
	}
	if calls != 2 {
		t.Fatalf("UpdateByID 应触发 Before+AfterUpdate，实际调用 %d 次", calls)
	}
	// 不存在行：ErrNotFound 且不触发
	feEmpty := &fakeExec{}
	repoEmpty := orm.New[User](feEmpty, orm.WithHooks(h))
	calls = 0
	if err := repoEmpty.UpdateByID(ctx, 9, map[string]any{"status": 1}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("不存在行应 ErrNotFound: %v", err)
	}
	if calls != 0 {
		t.Fatalf("不存在行不应触发钩子: %d", calls)
	}
}
