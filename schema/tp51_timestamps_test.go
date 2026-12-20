package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

// RG20-033：TP51TimestampsTZ 生成 create_time/update_time（NOT NULL DEFAULT now()）
// 与可空 delete_time；不改变默认 TimestampsTZ/SoftDeletesTZ 行为。
func TestTP51TimestampsTZ(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("legacy_order", func(tbl *schema.Table) {
			tbl.BigIncrements("id")
			schema.TP51TimestampsTZ(tbl)
		})
	})
	if len(ss) != 1 {
		t.Fatalf("应生成 1 条 CREATE TABLE: %v", ss)
	}
	sql := ss[0]
	for _, want := range []string{
		`"create_time" TIMESTAMPTZ NOT NULL DEFAULT now()`,
		`"update_time" TIMESTAMPTZ NOT NULL DEFAULT now()`,
		`"delete_time" TIMESTAMPTZ`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("TP51TimestampsTZ 缺少 %q:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, "deleted_at") || strings.Contains(sql, "created_at") || strings.Contains(sql, "updated_at") {
		t.Fatalf("TP51TimestampsTZ 不应生成默认列名:\n%s", sql)
	}
	if strings.Contains(sql, `"delete_time" NOT NULL`) || strings.Contains(sql, `"delete_time" TIMESTAMPTZ NOT NULL`) {
		t.Fatalf("delete_time 必须可空:\n%s", sql)
	}
}
