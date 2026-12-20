package idempotency_test

import (
	"testing"
	"time"

	"github.com/baibanser/risego/v2/idempotency"
)

// 回归：EnsureTable 空表名报错；nil ctx 归一化为 Background 可正常建表。
func TestEnsureTableEmptyNameAndNilContext(t *testing.T) {
	ctx, db := openIdemDB(t)
	if err := idempotency.EnsureTable(ctx, db, idempotency.WithTable("")); errCode(err) != "invalid_argument" {
		t.Fatalf("空表名应 invalid_argument: %v", err)
	}
	if err := idempotency.EnsureTable(nil, db, idempotency.WithTable("idem_nil_ctx")); err != nil { //nolint:staticcheck // 验证 nil ctx 防御归一化
		t.Fatalf("nil ctx EnsureTable 应归一化成功: %v", err)
	}
}

// 回归 P-12：EnsureTable 为 updated_at 建索引（默认/自定义表、重复调用幂等）。
func TestEnsureTableCreatesUpdatedAtIndex(t *testing.T) {
	ctx, db := openIdemDB(t)

	indexFor := func(table string) string {
		t.Helper()
		rows, err := db.Query(ctx, `SELECT indexname FROM pg_indexes
  WHERE schemaname = current_schema() AND tablename = $1 AND indexdef LIKE '%(updated_at)%'`, table)
		if err != nil {
			t.Fatalf("查询索引失败: %v", err)
		}
		defer rows.Close()
		name := ""
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			if name != "" {
				t.Fatalf("表 %s 存在多个 updated_at 索引", table)
			}
			name = n
		}
		return name
	}

	mustEnsure(t, ctx, db)
	if idx := indexFor("rise_idempotency_keys"); idx != "idx_rise_idempotency_keys_updated_at" {
		t.Fatalf("默认表 updated_at 索引异常: %q", idx)
	}

	// 自定义表 + 重复 EnsureTable 幂等
	mustEnsure(t, ctx, db, idempotency.WithTable("idem_custom"))
	mustEnsure(t, ctx, db, idempotency.WithTable("idem_custom"))
	if idx := indexFor("idem_custom"); idx != "idx_idem_custom_updated_at" {
		t.Fatalf("自定义表 updated_at 索引异常: %q", idx)
	}

	// Cleanup 行为与上限保持不变
	_, err := db.Exec(ctx, `INSERT INTO "rise_idempotency_keys"
  (scope, key, request_hash, state, response_status, response_body, updated_at)
  VALUES ('s', 'old', 'h', 'completed', 200, '\x'::bytea, now() - interval '2 hours')`)
	if err != nil {
		t.Fatal(err)
	}
	n, err := idempotency.Cleanup(ctx, db, time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("Cleanup = %d, %v; want 1", n, err)
	}
}
