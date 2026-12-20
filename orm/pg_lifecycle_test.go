package orm_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// ORM 全生命周期跑在 PostgreSQL 上。
func TestORMLifecyclePG(t *testing.T) {
	ctx, db := openTestDB(t, database.WithLogger(nil))

	// 建表
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS "orm_pg_user" (
  id BIGSERIAL PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE IF NOT EXISTS "orm_pg_post" (
  id BIGSERIAL PRIMARY KEY,
  user_id BIGINT NOT NULL,
  title TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}

	// ORM 模型
	repo := orm.New[PGUser](db)
	posts := orm.New[PGPost](db)

	// Create（回填自增 ID + 时间戳）
	u := &PGUser{Username: "tom"}
	if err := repo.Create(ctx, u); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if u.ID == 0 {
		t.Fatal("自增 ID 应回填")
	}

	// Find
	found, err := repo.Find(ctx, u.ID)
	if err != nil {
		chain := err
		for i := 0; i < 5; i++ {
			t.Logf("find err[%d]: %T: %v", i, chain, chain)
			chain = errors.Unwrap(chain)
			if chain == nil {
				break
			}
		}
		t.Fatalf("Find 失败")
	}

	// Save（更新路径）
	found.Username = "tom-updated"
	if err := repo.Save(ctx, found); err != nil {
		t.Fatalf("Save: %v", err)
	}
	updated, _ := repo.Find(ctx, u.ID)
	if updated.Username != "tom-updated" {
		t.Fatalf("Save 后应更新: %+v", updated)
	}

	// Paginate
	page, err := repo.Query(ctx).Paginate(ctx, 1, 10)
	if err != nil || page.Total != 1 {
		t.Fatalf("Paginate: %v total=%d", err, page.Total)
	}

	// 软删除 → ErrNotFound → Unscoped → Restore
	if err := repo.Delete(ctx, u.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Find(ctx, u.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除后 Find 应 ErrNotFound: %v", err)
	}
	// Restore
	if err := repo.Restore(ctx, u.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored, err := repo.Find(ctx, u.ID)
	if err != nil || restored.DeletedAt != nil {
		t.Fatalf("Restore 后应可 Find 且 deleted_at 为 NULL: %v %+v", err, restored)
	}

	// LoadHasMany
	for i := 1; i <= 2; i++ {
		if _, err := db.Raw(ctx, `INSERT INTO "orm_pg_post" (user_id, title) VALUES ($1, $2)`,
			u.ID, "post"); err != nil {
			t.Fatal(err)
		}
	}
	grouped, err := orm.LoadHasMany[PGUser, PGPost](ctx, posts, []PGUser{*u}, "ID", "user_id")
	if err != nil || len(grouped[u.ID]) != 2 {
		t.Fatalf("LoadHasMany: %v count=%d", err, len(grouped[u.ID]))
	}

	// 唯一约束
	dup := &PGUser{Username: "tom-updated"}
	if err := repo.Create(ctx, dup); err == nil {
		t.Fatal("唯一约束冲突应报错")
	}
}

// PGUser / PGPost 模型。
type PGUser struct {
	orm.Model
	Username string `db:"username"`
}

func (PGUser) TableName() string { return "orm_pg_user" }

type PGPost struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (PGPost) TableName() string { return "orm_pg_post" }
