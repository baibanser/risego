package idempotency

import (
	"strings"
	"testing"
)

// 回归：索引名由表基名派生，长名称截断+哈希，非法表名返回错误。
func TestIdempotencyIndexNameBranches(t *testing.T) {
	q, err := idempotencyIndexName("app.users")
	if err != nil || q != `"idx_users_updated_at"` {
		t.Fatalf("schema 限定表索引名不符: q=%q err=%v", q, err)
	}
	longTable := "very_long_idempotency_table_name_" + strings.Repeat("x", 64)
	q, err = idempotencyIndexName(longTable)
	if err != nil {
		t.Fatalf("长表名索引名生成失败: %v", err)
	}
	inner := strings.Trim(q, `"`)
	if len(inner) > 63 || inner[:4] != "idx_" || inner[len(inner)-9] != '_' {
		t.Fatalf("长索引名应截断并附加哈希后缀: len=%d q=%q", len(inner), q)
	}
	if _, err := idempotencyIndexName("bad;name"); err == nil {
		t.Fatal("非法表名应返回错误")
	}
}
