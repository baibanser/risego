//go:build integration

package orm_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type pgVersionDoc struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Status   int    `db:"status"`
	Version  int64  `db:"version"`
}

func (pgVersionDoc) TableName() string { return "orm_version_doc" }

type pgVersionUIDoc struct {
	orm.UUIDModel
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Version  int64  `db:"version"`
}

func (pgVersionUIDoc) TableName() string { return "orm_version_ui_doc" }

func TestVersionOptimisticLockPostgreSQL(t *testing.T) {
	ctxBase, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_version_doc"`,
		`CREATE TABLE "orm_version_doc" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  title TEXT NOT NULL,
  status INTEGER NOT NULL DEFAULT 1,
  version BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`DROP TABLE IF EXISTS "orm_version_ui_doc"`,
		`CREATE TABLE "orm_version_ui_doc" (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id TEXT NOT NULL,
  title TEXT NOT NULL,
  version BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
	} {
		if _, err := db.Raw(ctxBase, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	repo := orm.New[pgVersionDoc](db, orm.WithTenantColumn[pgVersionDoc]("tenant_id"), orm.WithVersionColumn[pgVersionDoc]("version"))
	ctxA := tenant.WithID(ctxBase, "tenant-a")
	ctxB := tenant.WithID(ctxBase, "tenant-b")

	m := &pgVersionDoc{Title: "v1", Status: 1, Version: 1}
	if err := repo.Create(ctxA, m); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.ID == 0 || m.TenantID != "tenant-a" {
		t.Fatalf("Create 回填错误: %+v", m)
	}
	loaded, err := repo.Find(ctxA, m.ID)
	if err != nil || loaded.Version != 1 || loaded.Title != "v1" {
		t.Fatalf("Find: %+v err=%v", loaded, err)
	}

	// 并发/陈旧快照 Save：一个成功，另一个版本冲突。
	first := *loaded
	second := *loaded
	first.Title = "first"
	second.Title = "second"
	if err := repo.Save(ctxA, &first); err != nil {
		t.Fatalf("第一个 Save 失败: %v", err)
	}
	if first.Version != 2 {
		t.Fatalf("Save 版本应为 2: %d", first.Version)
	}
	if err := repo.Save(ctxA, &second); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("陈旧 Save 应 ErrConflict: %v", err)
	}
	if second.Version != 1 {
		t.Fatalf("冲突失败不应改模型版本: %d", second.Version)
	}
	// 跨租户不可见/不可更新，且不误报版本冲突。
	if _, err := repo.Find(ctxB, m.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("跨租户 Find 应 NotFound: %v", err)
	}
	if err := repo.UpdateByID(ctxB, m.ID, map[string]any{"title": "hack", "version": int64(2)}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("跨租户 UpdateByID 应 NotFound: %v", err)
	}

	// UpdateByID 正确/错误版本。
	if err := repo.UpdateByID(ctxA, m.ID, map[string]any{"title": "u2", "version": int64(1)}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧版本 UpdateByID 应冲突: %v", err)
	}
	if err := repo.UpdateByID(ctxA, m.ID, map[string]any{"title": "u2", "version": int64(2)}); err != nil {
		t.Fatalf("UpdateByID 当前版本失败: %v", err)
	}
	if got, _ := repo.Find(ctxA, m.ID); got == nil || got.Version != 3 || got.Title != "u2" {
		t.Fatalf("UpdateByID 后版本/值错误: %+v", got)
	}

	// UpdatePatch + ExpectVersion。
	type titlePatch struct {
		Title  orm.Optional[string] `db:"title"`
		Status orm.Optional[int]    `db:"status"`
	}
	if _, err := repo.UpdatePatch(ctxA, m.ID, orm.PatchOf[pgVersionDoc](&titlePatch{Title: orm.Some("patch")})); errs.ErrInvalid == nil || tnCode(err) != "invalid_argument" {
		t.Fatalf("缺 ExpectVersion 应拒绝: %v", err)
	}
	if _, err := repo.UpdatePatch(ctxA, m.ID, orm.PatchOf[pgVersionDoc](&titlePatch{Title: orm.Some("patch"), Status: orm.Some(7)}), orm.ExpectVersion(3)); err != nil {
		t.Fatalf("UpdatePatch: %v", err)
	}
	if got, _ := repo.Find(ctxA, m.ID); got == nil || got.Version != 4 || got.Title != "patch" || got.Status != 7 {
		t.Fatalf("UpdatePatch 结果错误: %+v", got)
	}

	// UpdateChanged 仅写变更列 + 版本回填。
	before := *loaded
	before.Title = "patch"
	before.Status = 7
	before.Version = 4
	after := before
	after.Title = "changed"
	if n, err := repo.UpdateChanged(ctxA, m.ID, &before, &after, orm.ExpectVersion(4)); err != nil || n != 1 {
		t.Fatalf("UpdateChanged: n=%d err=%v", n, err)
	}
	if after.Version != 5 {
		t.Fatalf("UpdateChanged 未回填版本: %d", after.Version)
	}
	if got, _ := repo.Find(ctxA, m.ID); got == nil || got.Version != 5 || got.Title != "changed" || got.Status != 7 {
		t.Fatalf("UpdateChanged 结果错误: %+v", got)
	}

	// 真实并发竞争：两个 goroutine 用同一期望版本，恰好一个成功一个冲突。
	cur, err := repo.Find(ctxA, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errsCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data := map[string]any{"title": "race", "version": cur.Version}
			if i == 1 {
				data["title"] = "race2"
			}
			errsCh <- repo.UpdateByID(ctxA, cur.ID, data)
		}(i)
	}
	wg.Wait()
	close(errsCh)
	var okCount, conflictCount int
	for e := range errsCh {
		switch {
		case e == nil:
			okCount++
		case errors.Is(e, errs.ErrConflict):
			conflictCount++
		default:
			t.Fatalf("并发更新意外错误: %v", e)
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("并发版本锁应 1 成功 1 冲突: ok=%d conflict=%d", okCount, conflictCount)
	}

	// 事务回滚：版本与标题都不变。
	if err := db.Transaction(ctxA, func(txCtx context.Context, tx *database.Tx) error {
		txRepo := orm.New[pgVersionDoc](tx, orm.WithTenantColumn[pgVersionDoc]("tenant_id"), orm.WithVersionColumn[pgVersionDoc]("version"))
		if err := txRepo.UpdateByID(ctxA, cur.ID, map[string]any{"title": "rollback", "version": int64(6)}); err != nil {
			return err
		}
		return errors.New("force rollback")
	}); err == nil {
		t.Fatal("事务应回滚失败")
	}
	if got, _ := repo.Find(ctxA, m.ID); got == nil || got.Version != 6 || got.Title == "rollback" {
		t.Fatalf("回滚后状态不应变化: %+v", got)
	}

	// 软删除/恢复不递增版本，但受租户/软删除过滤。
	if err := repo.Delete(ctxA, m.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := repo.UpdateByID(ctxA, m.ID, map[string]any{"title": "gone", "version": int64(6)}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除后应 NotFound: %v", err)
	}
	if err := repo.Restore(ctxA, m.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got, _ := repo.Find(ctxA, m.ID); got == nil || got.Version != 6 {
		t.Fatalf("Restore 不应改变版本: %+v", got)
	}

	// UUID 主键与版本列组合。
	uiRepo := orm.New[pgVersionUIDoc](db, orm.WithUUIDPK[pgVersionUIDoc](), orm.WithTenantColumn[pgVersionUIDoc]("tenant_id"), orm.WithVersionColumn[pgVersionUIDoc]("version"))
	um := &pgVersionUIDoc{Title: "uuid", Version: 1}
	if err := uiRepo.Create(ctxA, um); err != nil {
		t.Fatalf("UUID Create: %v", err)
	}
	if um.ID == "" || um.TenantID != "tenant-a" {
		t.Fatalf("UUID 回填错误: %+v", um)
	}
	um.Title = "uuid2"
	if err := uiRepo.Save(ctxA, um); err != nil {
		t.Fatalf("UUID Save: %v", err)
	}
	if um.Version != 2 {
		t.Fatalf("UUID Save 版本: %d", um.Version)
	}
}
