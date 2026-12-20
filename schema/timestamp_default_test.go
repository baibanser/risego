package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

// ADR-070：TimestampTZNow 输出裸 now() 默认值；Column.Default 对普通字符串加引号（函数名不会自动原样渲染）。
func TestTimestampTZNowAndStringDefaultQuoting(t *testing.T) {
	ss := stmts(t, func(b *schema.Builder) {
		b.Create("legacy_order", func(tb *schema.Table) {
			tb.UUID("id").Default("gen_random_uuid()")
			tb.TimestampTZNow("create_time")
			tb.TimestampTZNow("update_time")
			tb.TimestampTZ("delete_time").Nullable()
		})
	})
	if len(ss) != 1 {
		t.Fatalf("应生成 1 条 CREATE TABLE: %v", ss)
	}
	sql := ss[0]
	for _, want := range []string{
		`DEFAULT 'gen_random_uuid()'`,
		`"create_time" TIMESTAMPTZ NOT NULL DEFAULT now()`,
		`"update_time" TIMESTAMPTZ NOT NULL DEFAULT now()`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("缺少 %q:\n%s", want, sql)
		}
	}
	if strings.Contains(sql, `"delete_time" TIMESTAMPTZ NOT NULL`) {
		t.Fatalf("delete_time 应可空:\n%s", sql)
	}
}
