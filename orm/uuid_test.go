package orm_test

import (
	"context"
	"errors"
	"fmt"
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

	// CursorPaginate：v1.2.0 composite cursor 落地后 uuidPK 模型支持（ADR-011 遗留补全）
	page, err := repo.Query(ctx).CursorPaginate(ctx, "", 10)
	if err != nil {
		t.Fatalf("uuidPK CursorPaginate 应可用: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("应返回 1 条: %d", len(page.Items))
	}

	// int64 模型回归：同库不同模型不受影响（见 sqlite_test.go 既有用例）
}

// UUID composite cursor 翻页（ADR-011 遗留补全，v1.2.0）。
func TestSQLiteUUIDCursorPaginate(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/uuid-cursor.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE IF NOT EXISTS "orm_uuid_doc" (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[UUIDDoc](db, orm.WithUUIDPK[UUIDDoc]())

	// 插入 5 条（逐条插入保证 created_at 递增可见性；间隔 sleep 不可行——
	// composite 游标以 (created_at, id) 排序，同秒内由 id 决胜，仍全序）
	for i := 0; i < 5; i++ {
		d := &UUIDDoc{Title: fmt.Sprintf("doc-%d", i)}
		if err := repo.Save(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	// 全翻页收集，断言不重不漏
	seen := map[string]bool{}
	pages := 0
	cursor := ""
	for {
		page, err := repo.Query(ctx).CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatalf("CursorPaginate: %v", err)
		}
		for _, it := range page.Items {
			if seen[it.ID] {
				t.Fatalf("游标翻页重复: %s", it.ID)
			}
			seen[it.ID] = true
		}
		pages++
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
		if pages > 10 {
			t.Fatal("翻页未终止")
		}
	}
	if len(seen) != 5 {
		t.Fatalf("应收集 5 条，实际 %d", len(seen))
	}
}

// UUID string 键关联加载（LoadHasManyStr/LoadBelongsToStr，v1.2.0）。
func TestSQLiteUUIDRelations(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/uuid-rel.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS "orm_uuid_doc" (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS "orm_uuid_post" (
  id TEXT PRIMARY KEY,
  doc_id TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	docs := orm.New[UUIDDoc](db, orm.WithUUIDPK[UUIDDoc]())
	posts := orm.New[UUIDPost](db, orm.WithUUIDPK[UUIDPost]())

	d1 := &UUIDDoc{Title: "d1"}
	if err := docs.Save(ctx, d1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		p := &UUIDPost{DocID: d1.ID, Body: fmt.Sprintf("body-%d", i)}
		if err := posts.Save(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// 无关联的 doc
	d2 := &UUIDDoc{Title: "d2"}
	if err := docs.Save(ctx, d2); err != nil {
		t.Fatal(err)
	}

	// HasManyStr
	grouped, err := orm.LoadHasManyStr[UUIDDoc, UUIDPost](ctx, posts, []UUIDDoc{*d1, *d2}, "ID", "doc_id")
	if err != nil {
		t.Fatal(err)
	}
	if len(grouped[d1.ID]) != 2 || len(grouped[d2.ID]) != 0 {
		t.Fatalf("HasManyStr 分组不符: d1=%d d2=%d", len(grouped[d1.ID]), len(grouped[d2.ID]))
	}

	// BelongsToStr（posts 反查 doc）
	belongs, err := orm.LoadBelongsToStr[UUIDPost, UUIDDoc](ctx, docs, grouped[d1.ID], "DocID", "id")
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := belongs[d1.ID]; !ok || b.Title != "d1" {
		t.Fatalf("BelongsToStr 不符: %+v", belongs)
	}
}

type UUIDDoc struct {
	orm.UUIDModel
	Title string `db:"title"`
}

func (UUIDDoc) TableName() string { return "orm_uuid_doc" }

type UUIDPost struct {
	orm.UUIDModel
	DocID string `db:"doc_id"`
	Body  string `db:"body"`
}

func (UUIDPost) TableName() string { return "orm_uuid_post" }
