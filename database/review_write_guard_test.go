package database_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

func TestReviewWriteModifiersRejectedAndScopeWhereAllowed(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE review_write_guard (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  status INTEGER NOT NULL,
  cnt INTEGER NOT NULL DEFAULT 0
)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO review_write_guard (tenant_id, status) VALUES
  ('t1', 1), ('t1', 1), ('t2', 1)`); err != nil {
		t.Fatalf("插入数据失败: %v", err)
	}
	countBy := func(status int) int64 {
		t.Helper()
		rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM review_write_guard WHERE status = $1`, status)
		if err != nil {
			t.Fatalf("计数失败: %v", err)
		}
		n, _ := rows[0]["n"].(int64)
		return n
	}

	if _, err := db.Table("review_write_guard").Where("status", 1).Limit(1).Update(ctx, map[string]any{"status": 9}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Limit+Update 应 invalid_argument: %v", err)
	}
	if countBy(9) != 0 {
		t.Fatal("被拒绝的 Limit+Update 不得修改任何行")
	}
	if _, err := db.Table("review_write_guard").Where("status", 1).OrderBy("id", "ASC").Delete(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("OrderBy+Delete 应 invalid_argument: %v", err)
	}
	if countBy(1) != 3 {
		t.Fatal("被拒绝的 OrderBy+Delete 不得删除任何行")
	}
	if _, err := db.Table("review_write_guard").Where("status", 1).Page(1, 1).Increment(ctx, "cnt", 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Page+Increment 应 invalid_argument: %v", err)
	}

	// ScopeWhere 单独可作为受保护 WHERE；与用户 WhereOr 组合时必须括号隔离。
	if n, err := db.Table("review_write_guard").ScopeWhere("tenant_id", "t1").Update(ctx, map[string]any{"status": 7}); err != nil || n != 2 {
		t.Fatalf("ScopeWhere-only Update: n=%d err=%v", n, err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM review_write_guard WHERE tenant_id = 't2' AND status = 1`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := rows[0]["n"].(int64); n != 1 {
		t.Fatalf("ScopeWhere 未阻止跨租户更新: t2 保留行数=%d", n)
	}
	if n, err := db.Table("review_write_guard").
		ScopeWhere("tenant_id", "t1").
		Where("status", 7).
		WhereOr("status", 1).
		Update(ctx, map[string]any{"status": 8}); err != nil || n != 2 {
		t.Fatalf("ScopeWhere+WhereOr Update: n=%d err=%v", n, err)
	}
	rows, err = db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM review_write_guard WHERE tenant_id = 't2' AND status = 1`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := rows[0]["n"].(int64); n != 1 {
		t.Fatalf("WhereOr 绕过了 ScopeWhere 分组: t2 保留行数=%d", n)
	}
}
