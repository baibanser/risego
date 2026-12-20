//go:build integration

package orm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type pgTenantOrder struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Title    string `db:"title"`
	Status   int    `db:"status"`
}

func (pgTenantOrder) TableName() string { return "orm_tenant_order" }

// ADR-048：真实 PostgreSQL 上验证行级租户隔离的读写/更新/删除/恢复/Upsert/OR 绕过防线。
func TestTenantIsolationPostgreSQL(t *testing.T) {
	ctxBase, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_tenant_order"`,
		`CREATE TABLE "orm_tenant_order" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  title TEXT NOT NULL,
  status INTEGER NOT NULL DEFAULT 1,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ,
  UNIQUE (tenant_id, title)
)`,
	} {
		if _, err := db.Raw(ctxBase, ddl); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	repo := orm.New[pgTenantOrder](db, orm.WithTenantColumn[pgTenantOrder]("tenant_id"))
	ctxA := tenant.WithID(ctxBase, "tenant-a")
	ctxB := tenant.WithID(ctxBase, "tenant-b")

	if _, err := repo.Query(ctxBase).Get(ctxBase); tnCode(err) != "unauthorized" {
		t.Fatalf("缺失租户应 unauthorized: %v", err)
	}

	a1 := &pgTenantOrder{Title: "shared", Status: 2}
	a2 := &pgTenantOrder{Title: "only-a", Status: 3}
	b1 := &pgTenantOrder{Title: "shared", Status: 4}
	for _, tc := range []struct {
		ctx context.Context
		m   *pgTenantOrder
		id  string
	}{
		{ctxA, a1, "tenant-a"}, {ctxA, a2, "tenant-a"}, {ctxB, b1, "tenant-b"},
	} {
		if err := repo.Create(tc.ctx, tc.m); err != nil {
			t.Fatalf("Create %s: %v", tc.m.Title, err)
		}
		if tc.m.TenantID != tc.id {
			t.Fatalf("租户字段未自动填充: %+v", tc.m)
		}
	}

	// 读隔离：A 只看到自己的两行；B 只看到自己一行。
	gotA, err := repo.Query(ctxA).Unscoped().OrderBy("id", orm.Asc).NoLimit().Get(ctxA)
	if err != nil {
		t.Fatalf("Get A: %v", err)
	}
	if len(gotA) != 2 || gotA[0].TenantID != "tenant-a" || gotA[1].TenantID != "tenant-a" {
		t.Fatalf("A 读隔离失败: %+v", gotA)
	}
	gotB, err := repo.Query(ctxB).Unscoped().NoLimit().Get(ctxB)
	if err != nil || len(gotB) != 1 || gotB[0].TenantID != "tenant-b" {
		t.Fatalf("B 读隔离失败: %+v err=%v", gotB, err)
	}
	// 跨租户按主键读取/计数/更新/删除均不可见。
	if _, err := repo.Find(ctxA, b1.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("A 不应读到 B 行: %v", err)
	}
	if n, err := orm.New[pgTenantOrder](db, orm.WithTenantColumn[pgTenantOrder]("tenant_id")).
		Query(ctxA).Unscoped().Count(ctxA); err != nil || n != 2 {
		t.Fatalf("A Count 应为 2: n=%d err=%v", n, err)
	}
	// WhereOr 试图绕过租户条件仍只返回 A 行。
	bypass, err := repo.Query(ctxA).Unscoped().Where("title", "only-a").WhereOr("tenant_id", "tenant-b").NoLimit().Get(ctxA)
	if err != nil {
		t.Fatalf("绕过尝试查询失败: %v", err)
	}
	if len(bypass) != 1 || bypass[0].TenantID != "tenant-a" || bypass[0].Title != "only-a" {
		t.Fatalf("WhereOr 不得绕过租户隔离: %+v", bypass)
	}
	// 跨租户更新/删除不可命中。
	if err := repo.UpdateByID(ctxA, b1.ID, map[string]any{"title": "hacked"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("A 更新 B 行应 NotFound: %v", err)
	}
	if err := repo.Delete(ctxA, b1.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("A 删除 B 行应 NotFound: %v", err)
	}
	if got, err := repo.Find(ctxB, b1.ID); err != nil || got.Title != "shared" || got.Status != 4 {
		t.Fatalf("B 行不应被跨租户修改/删除: %+v err=%v", got, err)
	}

	// 同租户更新 + 软删除/恢复。
	if err := repo.UpdateByID(ctxA, a1.ID, map[string]any{"title": "a-updated", "status": 5}); err != nil {
		t.Fatalf("同租户更新失败: %v", err)
	}
	if got, err := repo.Find(ctxA, a1.ID); err != nil || got.Title != "a-updated" || got.Status != 5 {
		t.Fatalf("同租户更新结果错误: %+v err=%v", got, err)
	}
	if err := repo.Delete(ctxA, a2.ID); err != nil {
		t.Fatalf("同租户删除失败: %v", err)
	}
	if _, err := repo.Find(ctxA, a2.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("软删后 Find 应 NotFound: %v", err)
	}
	if err := repo.Restore(ctxA, a2.ID); err != nil {
		t.Fatalf("Restore 失败: %v", err)
	}
	if got, err := repo.Find(ctxA, a2.ID); err != nil || got.Title != "only-a" {
		t.Fatalf("Restore 后结果错误: %+v err=%v", got, err)
	}
	if err := repo.Restore(ctxB, a2.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("B Restore A 行应 NotFound: %v", err)
	}

	// Upsert：相同业务键在不同租户互不冲突；租户内更新仅影响本租户。
	if _, err := repo.Query(ctxA).Unscoped().Upsert(ctxA,
		map[string]any{"title": "shared", "status": 9},
		[]string{"tenant_id", "title"}, []string{"status"}); err != nil {
		t.Fatalf("A Upsert: %v", err)
	}
	if got, err := repo.Find(ctxA, b1.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("A 不应读到 B: %v", err)
	} else {
		_ = got
	}
	bRow, err := repo.Query(ctxB).Unscoped().Where("title", "shared").First(ctxB)
	if err != nil || bRow.TenantID != "tenant-b" || bRow.Status != 4 {
		t.Fatalf("B 行被 A Upsert 污染: %+v err=%v", bRow, err)
	}
	aRow, err := repo.Query(ctxA).Unscoped().Where("title", "shared").First(ctxA)
	if err != nil || aRow.TenantID != "tenant-a" || aRow.Status != 9 {
		t.Fatalf("A Upsert 结果错误: %+v err=%v", aRow, err)
	}
	// 跨租户数据插入被拒绝。
	if err := repo.Create(ctxA, &pgTenantOrder{TenantID: "tenant-b", Title: "bad"}); tnCode(err) != "forbidden" {
		t.Fatalf("跨租户 Create 应 forbidden: %v", err)
	}
}

type pgTenantRelParent struct {
	orm.Model
	TenantID string             `db:"tenant_id"`
	Name     string             `db:"name"`
	Posts    []pgTenantRelChild `db:"-"`
	Tags     []pgTenantRelChild `db:"-"`
}

func (pgTenantRelParent) TableName() string { return "orm_tenant_rel_parent" }

type pgTenantRelChild struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	ParentID int64  `db:"parent_id"`
	Name     string `db:"name"`
}

func (pgTenantRelChild) TableName() string { return "orm_tenant_rel_child" }

// ADR-059：真实 PostgreSQL 上验证带租户的 HasMany / ManyToMany / Preload 隔离与跨租户中间表链接不泄露。
func TestTenantRelationIsolationPostgreSQL(t *testing.T) {
	ctxBase, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_tenant_rel_parent_child"`,
		`DROP TABLE IF EXISTS "orm_tenant_rel_child"`,
		`DROP TABLE IF EXISTS "orm_tenant_rel_parent"`,
		`CREATE TABLE "orm_tenant_rel_parent" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`CREATE TABLE "orm_tenant_rel_child" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  parent_id BIGINT NOT NULL,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`,
		`CREATE TABLE "orm_tenant_rel_parent_child" (
  parent_id BIGINT NOT NULL,
  child_id BIGINT NOT NULL,
  tenant_id TEXT NOT NULL
)`,
		`INSERT INTO "orm_tenant_rel_parent" (id, tenant_id, name) VALUES
  (1, 'tenant-a', 'p-a'), (3, 'tenant-b', 'p-b')`,
		`INSERT INTO "orm_tenant_rel_child" (id, tenant_id, parent_id, name) VALUES
  (10, 'tenant-a', 1, 'a-child'), (20, 'tenant-b', 1, 'b-cross-child')`,
		`INSERT INTO "orm_tenant_rel_parent_child" (parent_id, child_id, tenant_id) VALUES
  (1, 10, 'tenant-a'),
  (1, 20, 'tenant-b'),
  (3, 10, 'tenant-a'),
  (3, 20, 'tenant-b')`,
	} {
		if _, err := db.Raw(ctxBase, ddl); err != nil {
			t.Fatalf("建表/准备数据失败: %v", err)
		}
	}
	childRepo := orm.New[pgTenantRelChild](db, orm.WithTenantColumn[pgTenantRelChild]("tenant_id"))
	parentRepo := orm.New[pgTenantRelParent](db,
		orm.WithTenantColumn[pgTenantRelParent]("tenant_id"),
		orm.WithHasMany[pgTenantRelParent, pgTenantRelChild]("Posts", "ID", "parent_id", childRepo),
		orm.WithTenantManyToMany[pgTenantRelParent, pgTenantRelChild]("Tags", "ID", "orm_tenant_rel_parent_child", "parent_id", "child_id", "tenant_id", childRepo))

	ctxA := tenant.WithID(ctxBase, "tenant-a")
	ctxB := tenant.WithID(ctxBase, "tenant-b")
	gotA, err := parentRepo.Query(ctxA).Preload("Posts", "Tags").NoLimit().Get(ctxA)
	if err != nil || len(gotA) != 1 || gotA[0].ID != 1 {
		t.Fatalf("租户 A 父查询失败: %+v err=%v", gotA, err)
	}
	if len(gotA[0].Posts) != 1 || gotA[0].Posts[0].ID != 10 || gotA[0].Posts[0].TenantID != "tenant-a" {
		t.Fatalf("租户 A HasMany 混入跨租户子行: %+v", gotA[0].Posts)
	}
	if len(gotA[0].Tags) != 1 || gotA[0].Tags[0].ID != 10 || gotA[0].Tags[0].TenantID != "tenant-a" {
		t.Fatalf("租户 A ManyToMany 混入跨租户中间表链接: %+v", gotA[0].Tags)
	}

	gotB, err := parentRepo.Query(ctxB).Preload("Posts", "Tags").NoLimit().Get(ctxB)
	if err != nil || len(gotB) != 1 || gotB[0].ID != 3 {
		t.Fatalf("租户 B 父查询失败: %+v err=%v", gotB, err)
	}
	if len(gotB[0].Posts) != 0 {
		t.Fatalf("租户 B 不应看到其他租户的子行: %+v", gotB[0].Posts)
	}
	if len(gotB[0].Tags) != 1 || gotB[0].Tags[0].ID != 20 || gotB[0].Tags[0].TenantID != "tenant-b" {
		t.Fatalf("租户 B ManyToMany 应只返回本租户子行: %+v", gotB[0].Tags)
	}
}
