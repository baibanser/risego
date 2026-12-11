package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/orm"
)

// ORM 全生命周期跑在 SQLite 上（ADR-010：无需 Docker/PG）。
func TestSQLiteORMLifecycle(t *testing.T) {
	db, err := sqlite.Open(t.TempDir()+"/test.db", database.WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	// 建表（SQLite DDL）
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS "orm_sqlite_user" (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS "orm_sqlite_post" (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  title TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}

	// ORM 模型
	repo := orm.New[SQLiteUser](db)
	posts := orm.New[SQLitePost](db)

	// Create（回填自增 ID + 时间戳）
	u := &SQLiteUser{Username: "tom"}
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

	// LoadHasMany（SQLite 上验证关联）
	for i := 1; i <= 2; i++ {
		if _, err := db.Raw(ctx, `INSERT INTO "orm_sqlite_post" (user_id, title) VALUES ($1, $2)`,
			u.ID, "post"); err != nil {
			t.Fatal(err)
		}
	}
	grouped, err := orm.LoadHasMany[SQLiteUser, SQLitePost](ctx, posts, []SQLiteUser{*u}, "ID", "user_id")
	if err != nil || len(grouped[u.ID]) != 2 {
		t.Fatalf("LoadHasMany: %v count=%d", err, len(grouped[u.ID]))
	}

	// 唯一约束
	dup := &SQLiteUser{Username: "tom-updated"}
	if err := repo.Create(ctx, dup); err == nil {
		t.Fatal("唯一约束冲突应报错")
	}
}

// SQLiteUser / SQLitePost 模型（SQLite 测试专用表）。
type SQLiteUser struct {
	orm.Model
	Username string `db:"username"`
}

func (SQLiteUser) TableName() string { return "orm_sqlite_user" }

type SQLitePost struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (SQLitePost) TableName() string { return "orm_sqlite_post" }
