package database_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/database"
)

// 回归 B-01/B-05（真实 PostgreSQL）：行锁 + First 可执行；Count 对 Distinct/GroupBy/Having
// 返回与结果集一致的行数/组数。
func TestPGReviewFixesCountAndLock(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "review_fix_item"`,
		`CREATE TABLE "review_fix_item" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id INT NOT NULL,
  status TEXT NOT NULL
)`,
		`INSERT INTO "review_fix_item" (tenant_id, status) VALUES
  (1, 'a'), (1, 'a'), (1, 'b'), (2, 'b')`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("初始化: %v", err)
		}
	}
	t.Cleanup(func() { _, _ = db.Raw(context.Background(), `DROP TABLE IF EXISTS "review_fix_item"`) })

	// B-01：FOR UPDATE + First/Value 在真实 PG 上语法正确（原先生成 FOR UPDATE LIMIT 1）。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		row, err := tx.Table("review_fix_item").Where("id", 1).ForUpdate().First(ctx)
		if err != nil {
			t.Fatalf("ForUpdate+First: %v", err)
		}
		if row["status"] != "a" {
			t.Fatalf("ForUpdate+First 返回异常: %#v", row)
		}
		v, err := tx.Table("review_fix_item").Where("tenant_id", 2).ForShare().Value(ctx, "status")
		if err != nil || v != "b" {
			t.Fatalf("ForShare+Value: %v %v", v, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("事务: %v", err)
	}

	cases := []struct {
		name string
		qb   *database.QueryBuilder
		want int64
	}{
		{"plain", db.Table("review_fix_item").Where("tenant_id", 1), 3},
		{"distinct", db.Table("review_fix_item").Distinct("status").Field("status"), 2},
		{"group", db.Table("review_fix_item").GroupBy("status").Field("status"), 2},
		{"having-raw", db.Table("review_fix_item").Where("tenant_id", 1).GroupBy("status").Field("status").HavingRaw("count(*) > ?", 1), 1},
		{"group-where", db.Table("review_fix_item").Where("tenant_id", 1).GroupBy("status").Field("status"), 2},
	}
	for _, tc := range cases {
		n, err := tc.qb.Count(ctx)
		if err != nil {
			t.Fatalf("%s Count: %v", tc.name, err)
		}
		if n != tc.want {
			t.Fatalf("%s Count = %d, want %d", tc.name, n, tc.want)
		}
	}
}
