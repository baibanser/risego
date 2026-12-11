package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/orm"
)

// UUID 主键模型全生命周期（ADR-011，SQLite 测试）。
// DDL 默认值模拟 PG gen_random_uuid()：Save 空主键 → Create → DB 生成 → RETURNING 回填。
func TestSQLiteUUIDPKLifecycle(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/uuid.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS "orm_uuid_doc" (
  id TEXT PRIMARY KEY DEFAULT (lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)),2) || '-' || substr('89ab',abs(random()) % 4 + 1, 1) || substr(hex(randomblob(2)),2) || '-' || hex(randomblob(6)))),
  title TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}

	repo := orm.New[UUIDDoc](db, orm.WithUUIDPK[UUIDDoc]())

	// Save（空主键 → Create 分支；DB 生成 UUID → RETURNING 回填）
	doc := &UUIDDoc{Title: "first"}
	if err := repo.Save(ctx, doc); err != nil {
		t.Fatalf("Save(create): %v", err)
	}
	if doc.ID == "" {
		t.Fatal("UUID 主键应回填")
	}
	id := doc.ID

	// Find（id any 签名）
	found, err := repo.Find(ctx, id)
	if err != nil || found.Title != "first" {
		t.Fatalf("Find: %v %+v", err, found)
	}

	// UpdateByID
	if err := repo.UpdateByID(ctx, id, map[string]any{"title": "updated"}); err != nil {
		t.Fatalf("UpdateByID: %v", err)
	}
	updated, _ := repo.Find(ctx, id)
	if updated.Title != "updated" {
		t.Fatalf("更新未生效: %+v", updated)
	}

	// Save（非零主键 → 更新分支）
	updated.Title = "saved"
	if err := repo.Save(ctx, updated); err != nil {
		t.Fatalf("Save(update): %v", err)
	}

	// Delete（软删除）→ ErrNotFound → Restore
	if err := repo.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Find(ctx, id); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删除后应 ErrNotFound: %v", err)
	}
	if err := repo.Restore(ctx, id); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := repo.Find(ctx, id); err != nil {
		t.Fatalf("Restore 后应可 Find: %v", err)
	}

	// CursorPaginate 应拒绝
	if _, err := repo.Query(ctx).CursorPaginate(ctx, "", 10); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("uuidPK CursorPaginate 应报 invalid_argument: %v", err)
	}

	// int64 模型回归：同库不同模型不受影响（见 sqlite_test.go 既有用例）
}

type UUIDDoc struct {
	orm.UUIDModel
	Title string `db:"title"`
}

func (UUIDDoc) TableName() string { return "orm_uuid_doc" }
