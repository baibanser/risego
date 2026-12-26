package orm_test

import (
	"testing"

	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/tenant"
)

type reviewSoftRow struct {
	orm.Model
	TenantID string `db:"tenant_id"`
	Status   int    `db:"status"`
}

func (reviewSoftRow) TableName() string { return "review_soft_rows" }

func TestReviewSoftDeleteProtectedFromOrAndTenantScopes(t *testing.T) {
	ctxBase, db := openTestDB(t)
	if _, err := db.Raw(ctxBase, `CREATE TABLE review_soft_rows (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  status INTEGER NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if _, err := db.Raw(ctxBase, `INSERT INTO review_soft_rows (tenant_id, status, deleted_at) VALUES
  ('tenant-a', 1, NULL),
  ('tenant-a', 2, now()),
  ('tenant-b', 1, NULL)`); err != nil {
		t.Fatalf("插入数据失败: %v", err)
	}
	repo := orm.New[reviewSoftRow](db, orm.WithTenantColumn[reviewSoftRow]("tenant_id"))
	ctxA := tenant.WithID(ctxBase, "tenant-a")

	// WhereOr 不能绕过软删除。
	rows, err := repo.Query(ctxA).Where("status", 1).WhereOr("status", 2).Limit(10).Get(ctxA)
	if err != nil {
		t.Fatalf("WhereOr 查询: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != 1 || rows[0].DeletedAt != nil {
		t.Fatalf("默认查询应只返回未软删租户 A 行: %+v", rows)
	}

	// Scope 内 WhereOr 同样不能绕过软删除。
	rows, err = repo.Query(ctxA).Scope(func(b *orm.Builder[reviewSoftRow]) {
		b.WhereOr("status", 1)
	}).Limit(10).Get(ctxA)
	if err != nil {
		t.Fatalf("Scope 查询: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != 1 || rows[0].DeletedAt != nil {
		t.Fatalf("Scope+WhereOr 不应返回软删行: %+v", rows)
	}

	// Unscoped 只移除软删除，租户隔离必须保留。
	rows, err = repo.Query(ctxA).Unscoped().Limit(10).Get(ctxA)
	if err != nil {
		t.Fatalf("Unscoped 查询: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("Unscoped 应返回租户 A 的 2 行（含软删）: %+v", rows)
	}
	for _, r := range rows {
		if r.TenantID != "tenant-a" {
			t.Fatalf("Unscoped 泄漏其他租户行: %+v", r)
		}
	}

	// OnlyTrashed 只返回软删行且保留租户隔离。
	rows, err = repo.Query(ctxA).OnlyTrashed().Limit(10).Get(ctxA)
	if err != nil {
		t.Fatalf("OnlyTrashed 查询: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != 2 || rows[0].TenantID != "tenant-a" {
		t.Fatalf("OnlyTrashed 结果错误: %+v", rows)
	}
}
