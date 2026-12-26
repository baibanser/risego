package orm_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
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
func TestPGCursorPaginatePreservesFiltersRealDB(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_cursor_item" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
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
func TestPGUUIDCursorPaginatePreservesFiltersRealDB(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_uuid_cursor_item" (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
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
		Field("orm_cursor_item.id", "orm_cursor_item.name").
		Join("other", database.On("orm_cursor_item.id", "=", "other.item_id")).
		Where("tenant_id", 7).
		OrderBy("name", database.Desc).
		NoLimit() // 原 Builder 自查显式范围；CursorPaginate 在克隆上自带 limit
	if _, err := b.CursorPaginate(context.Background(), "", 5); err != nil {
		t.Fatalf("CursorPaginate: %v", err)
	}
	sql := fe.querySQL[0]
	for _, want := range []string{
		`JOIN "other"`, `"tenant_id"`, `ORDER BY "orm_cursor_item"."id" ASC`, `LIMIT 6`,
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

// 回归 ORM-001/004：uint 主键的游标编码不得 panic（超 int64 时回退空游标）。
func TestCursorPaginateUintPrimaryKeyNoPanic(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id", "name"}, [][]any{{uint64(7), "a"}, {uint64(8), "b"}}), nil
	}}
	repo := orm.New[uintPKDoc](fe)
	res, err := repo.Query(ctx).CursorPaginate(ctx, "", 1)
	if err != nil {
		t.Fatalf("uint 主键 CursorPaginate: %v", err)
	}
	if !res.HasMore || res.NextCursor == "" {
		t.Fatalf("应生成下一页游标: %+v", res)
	}
	decoded, err := base64.StdEncoding.DecodeString(res.NextCursor)
	if err != nil || string(decoded) != "7" {
		t.Fatalf("游标应编码 int64 主键: decoded=%q err=%v", decoded, err)
	}

	// 超 MaxInt64 的 uint 主键不得 panic，回退空游标。
	feOver := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		return rowsOf([]string{"id", "name"}, [][]any{{uint64(math.MaxUint64), "a"}, {uint64(8), "b"}}), nil
	}}
	repoOver := orm.New[uintPKDoc](feOver)
	if res, err := repoOver.Query(ctx).CursorPaginate(ctx, "", 1); err != nil || res.NextCursor != "" {
		t.Fatalf("超范围主键应回退空游标且无 panic: %+v err=%v", res, err)
	}
}

// 回归 B-01：CursorPaginate 的 LIMIT 探测必须渲染在锁定子句之前。
func TestBuilderCursorPaginateLimitBeforeLockClause(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[CursorItem](fe)
	if _, err := repo.Query(context.Background()).ForUpdate().CursorPaginate(context.Background(), "", 5); err != nil {
		t.Fatalf("CursorPaginate: %v", err)
	}
	sql := fe.querySQL[0]
	li := strings.Index(sql, "LIMIT 6")
	li2 := strings.Index(sql, "FOR UPDATE")
	if li < 0 || li2 < 0 || li > li2 {
		t.Fatalf("LIMIT 6 应位于 FOR UPDATE 之前: %s", sql)
	}

	fe2 := &fakeExec{}
	repo2 := orm.New[CursorItem](fe2)
	if _, err := repo2.Query(context.Background()).ForShare().CursorPaginate(context.Background(), "", 3); err != nil {
		t.Fatalf("CursorPaginate ForShare: %v", err)
	}
	sql2 := fe2.querySQL[0]
	if !strings.HasSuffix(sql2, ` LIMIT 4 FOR SHARE`) {
		t.Fatalf("ForShare 游标 SQL 顺序不符: %s", sql2)
	}
}

// 回归 B-08：Field 显式选列必须包含游标键列，否则返回 invalid_argument，不再静默重复第一页。
func TestCursorPaginateFieldSelectionValidation(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{}
	repo := orm.New[CursorItem](fe)

	if _, err := repo.Query(ctx).Field("name").CursorPaginate(ctx, "", 5); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("缺少主键的选列应返回 invalid_argument: %v", err)
	}
	if len(fe.querySQL) != 0 {
		t.Fatalf("校验失败不应执行 SQL: %v", fe.querySQL)
	}
	if _, err := repo.Query(ctx).Field("name").Field("id").CursorPaginate(ctx, "", 5); err != nil {
		t.Fatalf("包含主键的选列应成功: %v", err)
	}
	sql := fe.querySQL[0]
	if !strings.Contains(sql, `SELECT "name", "id"`) || !strings.Contains(sql, `LIMIT 6`) {
		t.Fatalf("选列 SQL 异常: %s", sql)
	}

	ufe := &fakeExec{}
	urepo := orm.New[UUIDCursorItem](ufe, orm.WithUUIDPK[UUIDCursorItem]())
	if _, err := urepo.Query(ctx).Field("name").CursorPaginate(ctx, "", 5); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("UUID 缺少 created_at/主键应 invalid: %v", err)
	}
	if _, err := urepo.Query(ctx).Field("id", "name").CursorPaginate(ctx, "", 5); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("UUID 缺少 created_at 应 invalid: %v", err)
	}
	if _, err := urepo.Query(ctx).Field("created_at", "id", "name").CursorPaginate(ctx, "", 5); err != nil {
		t.Fatalf("UUID 完整选列应成功: %v", err)
	}
	usql := ufe.querySQL[0]
	if !strings.Contains(usql, `ORDER BY "orm_uuid_cursor_item"."created_at" ASC, "orm_uuid_cursor_item"."id" ASC`) || !strings.Contains(usql, `LIMIT 6`) {
		t.Fatalf("UUID 游标 SQL 异常: %s", usql)
	}
}

// 回归 B-08：真实 PG 上按显式选列翻页不重复第一页。
func TestPGCursorPaginateFieldSelectionRealDB(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "orm_cursor_field_item" (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ)`); err != nil {
		t.Fatal(err)
	}
	repo := orm.New[CursorFieldItem](db)
	for i := 0; i < 3; i++ {
		if err := repo.Create(ctx, &CursorFieldItem{Name: fmt.Sprintf("f-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.Query(ctx).Field("name").CursorPaginate(ctx, "", 2); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("真实 DB 缺主键选列应 invalid: %v", err)
	}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; ; page++ {
		res, err := repo.Query(ctx).Field("id", "name").CursorPaginate(ctx, cursor, 2)
		if err != nil {
			t.Fatalf("CursorPaginate: %v", err)
		}
		for _, it := range res.Items {
			if seen[it.Name] {
				t.Fatalf("游标翻页重复: %s", it.Name)
			}
			seen[it.Name] = true
		}
		if !res.HasMore {
			break
		}
		if res.NextCursor == "" || res.NextCursor == base64.StdEncoding.EncodeToString([]byte("0")) {
			t.Fatalf("游标异常: %q", res.NextCursor)
		}
		cursor = res.NextCursor
		if page > 5 {
			t.Fatal("翻页未终止")
		}
	}
	if len(seen) != 3 {
		t.Fatalf("应翻出 3 条，实际 %d", len(seen))
	}
}

type CursorFieldItem struct {
	orm.Model
	Name string `db:"name"`
}

func (CursorFieldItem) TableName() string { return "orm_cursor_field_item" }
