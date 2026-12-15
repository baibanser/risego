package orm_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/orm"
)

type CursorItem struct {
	orm.Model
	TenantID int64  `db:"tenant_id"`
	Name     string `db:"name"`
}

func (CursorItem) TableName() string { return "orm_cursor_item" }

type UUIDCursorItem struct {
	orm.UUIDModel
	TenantID int64  `db:"tenant_id"`
	Name     string `db:"name"`
}

func (UUIDCursorItem) TableName() string { return "orm_uuid_cursor_item" }

// F-03：CursorPaginate 必须保留 Builder 上已累积的过滤条件；自定义 OrderBy 由
// keyset 排序接管，且不修改原 Builder。
func TestSQLiteCursorPaginatePreservesFilters(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/cursor_filter.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_cursor_item" (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[CursorItem](db)
	for i := 0; i < 3; i++ {
		if err := repo.Create(ctx, &CursorItem{TenantID: 1, Name: fmt.Sprintf("t1-%d", i)}); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if err := repo.Create(ctx, &CursorItem{TenantID: 2, Name: fmt.Sprintf("t2-%d", i)}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 带 Where + 自定义 OrderBy 翻页：只返回 tenant=1，且分页完整
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page, err := repo.Query(ctx).
			Where("tenant_id", 1).
			OrderBy("name", database.Desc).
			CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatalf("CursorPaginate: %v", err)
		}
		for _, it := range page.Items {
			if it.TenantID != 1 {
				t.Fatalf("过滤条件丢失：返回了其他租户数据 %+v", it)
			}
			if seen[it.Name] {
				t.Fatalf("游标翻页重复: %s", it.Name)
			}
			seen[it.Name] = true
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
	if pages != 2 || len(seen) != 3 {
		t.Fatalf("应为 2 页 3 条，实际 pages=%d items=%d", pages, len(seen))
	}

	// 软删除 + Unscoped 与过滤条件组合
	var first CursorItem
	items, err := repo.Query(ctx).Where("tenant_id", 1).NoLimit().Get(ctx)
	if err != nil || len(items) != 3 {
		t.Fatalf("查询全部 tenant=1: %v %d", err, len(items))
	}
	first = items[0]
	if err := repo.Delete(ctx, first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	scoped, err := repo.Query(ctx).Where("tenant_id", 1).CursorPaginate(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.Items) != 2 {
		t.Fatalf("软删过滤丢失: 期望 2 条，实际 %d", len(scoped.Items))
	}
	unscoped, err := repo.Query(ctx).Unscoped().Where("tenant_id", 1).CursorPaginate(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(unscoped.Items) != 3 {
		t.Fatalf("Unscoped 应包含软删项: 期望 3 条，实际 %d", len(unscoped.Items))
	}
}

// F-03：UUID 主键 composite 游标同样保留过滤条件。
func TestSQLiteUUIDCursorPaginatePreservesFilters(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/uuid_cursor_filter.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_uuid_cursor_item" (
  id TEXT PRIMARY KEY,
  tenant_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at TEXT NOT NULL DEFAULT (datetime('now')),
  deleted_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[UUIDCursorItem](db, orm.WithUUIDPK[UUIDCursorItem]())
	for i := 0; i < 3; i++ {
		if err := repo.Save(ctx, &UUIDCursorItem{TenantID: 1, Name: fmt.Sprintf("u1-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := repo.Save(ctx, &UUIDCursorItem{TenantID: 2, Name: fmt.Sprintf("u2-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		page, err := repo.Query(ctx).Where("tenant_id", 1).CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatalf("UUID CursorPaginate: %v", err)
		}
		for _, it := range page.Items {
			if it.TenantID != 1 {
				t.Fatalf("UUID 过滤条件丢失：返回其他租户 %+v", it)
			}
			if seen[it.Name] {
				t.Fatalf("UUID 游标重复: %s", it.Name)
			}
			seen[it.Name] = true
		}
		if !page.HasMore {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 3 {
		t.Fatalf("应有 3 条 tenant=1，实际 %d", len(seen))
	}
}

// F-03：断言生成的 SQL 含既有 Where/Join、重置游标排序且不污染原 Builder。
func TestBuilderCursorPaginateSQLClonesBuilder(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[CursorItem](fe)
	b := repo.Query(context.Background()).
		Join("other", database.On("orm_cursor_item.id", "=", "other.item_id")).
		Where("tenant_id", 7).
		OrderBy("name", database.Desc)
	if _, err := b.CursorPaginate(context.Background(), "", 5); err != nil {
		t.Fatalf("CursorPaginate: %v", err)
	}
	sql := fe.querySQL[0]
	for _, want := range []string{
		`JOIN "other"`, `"tenant_id"`, `ORDER BY "id" ASC`, `LIMIT 6`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("cursor SQL 缺少 %q: %s", want, sql)
		}
	}
	if strings.Contains(sql, `ORDER BY "name"`) {
		t.Fatalf("游标分页应重置调用方排序: %s", sql)
	}
	if n := strings.Count(sql, "IS NULL"); n != 1 {
		t.Fatalf("软删除条件应恰好出现一次，实际 %d: %s", n, sql)
	}

	// 原 Builder 未被污染：后续 Get 仍按调用方排序且无游标 LIMIT
	if _, err := b.Get(context.Background()); err != nil {
		t.Fatalf("原 Builder Get: %v", err)
	}
	sql2 := fe.querySQL[1]
	if !strings.Contains(sql2, `ORDER BY "name" DESC`) || strings.Contains(sql2, "LIMIT 6") {
		t.Fatalf("CursorPaginate 不应修改原 Builder: %s", sql2)
	}
}
