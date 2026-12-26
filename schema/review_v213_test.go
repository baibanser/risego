package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

// P3-A：Default 数字字面量边界：仅符号/非数字（"-"/"+"/"-."）与 "-" 等按字符串字面量安全引用；
// "007" 保留前导零按字符串默认值输出。
func TestReviewV213DefaultNumericLiteralBoundary(t *testing.T) {
	b := &schema.Builder{}
	b.Create("v213_defaults", func(tbl *schema.Table) {
		tbl.String("dash", 8).Default("-")
		tbl.String("plus", 8).Default("+")
		tbl.String("dot", 8).Default("-.")
		tbl.String("code", 8).Default("007")
		tbl.Decimal("price", 10, 2).Default("1.25")
	})
	ddl := strings.Join(b.Statements(), "\n")
	for _, want := range []string{
		`DEFAULT '-'`, `DEFAULT '+'`, `DEFAULT '-.'`, `DEFAULT '007'`, `DEFAULT 1.25`,
	} {
		if !strings.Contains(ddl, want) {
			t.Fatalf("DDL 缺少 %q:\n%s", want, ddl)
		}
	}
}

func assertV213Panic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s 应 panic", name)
		}
	}()
	fn()
}

// P3-A：表名最多 schema.table 两段；两段表名合法。
func TestReviewV213TableIdentifierSegments(t *testing.T) {
	assertV213Panic(t, "三段表名 Create", func() {
		(&schema.Builder{}).Create("a.b.c", func(tbl *schema.Table) { tbl.BigIncrements("id") })
	})
	assertV213Panic(t, "三段表名 DropTable", func() {
		(&schema.Builder{}).DropTable("a.b.c")
	})
	assertV213Panic(t, "三段表名 AddColumn", func() {
		(&schema.Builder{}).AddColumn("a.b.c", `"x" INT`)
	})
	b := &schema.Builder{}
	b.Create("public.v213_tbl", func(tbl *schema.Table) { tbl.BigIncrements("id") })
	if s := b.Statements(); len(s) != 1 || !strings.Contains(s[0], `CREATE TABLE IF NOT EXISTS "public"."v213_tbl"`) {
		t.Fatalf("schema.table 两段表名应合法: %v", s)
	}
}
