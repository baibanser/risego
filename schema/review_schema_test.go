package schema_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

func schemaDDL(t *testing.T, fn func(b *schema.Builder)) []string {
	t.Helper()
	b := &schema.Builder{}
	fn(b)
	return b.Statements()
}

func TestReviewColumnModifierOrderAndDeferredHandle(t *testing.T) {
	for _, order := range []string{"nullable-unique", "unique-nullable"} {
		ddl := schemaDDL(t, func(b *schema.Builder) {
			b.Create("review_cols", func(tbl *schema.Table) {
				c := tbl.String("email", 64)
				if order == "nullable-unique" {
					c.Nullable().Unique()
				} else {
					c.Unique().Nullable()
				}
			})
		})
		if len(ddl) != 1 || !strings.Contains(ddl[0], `"email" VARCHAR(64) UNIQUE`) || strings.Contains(ddl[0], "NOT NULL") {
			t.Fatalf("%s DDL 不符: %v", order, ddl)
		}
	}
	ddl := schemaDDL(t, func(b *schema.Builder) {
		b.Create("review_deferred", func(tbl *schema.Table) {
			c1 := tbl.String("a", 10)
			tbl.String("b", 10)
			c1.Unique()
		})
	})
	if len(ddl) != 1 {
		t.Fatalf("DDL 数量不符: %v", ddl)
	}
	if !strings.Contains(ddl[0], `"a" VARCHAR(10) NOT NULL UNIQUE`) || !strings.Contains(ddl[0], `"b" VARCHAR(10) NOT NULL`) {
		t.Fatalf("延迟句柄修饰错列: %s", ddl[0])
	}
	if strings.Contains(ddl[0], `"b" VARCHAR(10) NOT NULL UNIQUE`) {
		t.Fatalf("b 不应带 UNIQUE: %s", ddl[0])
	}
}

func TestReviewSchemaDefaultAndTypeValidation(t *testing.T) {
	ddl := schemaDDL(t, func(b *schema.Builder) {
		b.Create("review_defaults", func(tbl *schema.Table) {
			tbl.String("status", 32).Default("pending-review")
			tbl.String("author", 64).Default("O'Reilly")
			tbl.Decimal("amount", 10, 2).Default("0.00")
		})
	})
	if len(ddl) != 1 || !strings.Contains(ddl[0], `DEFAULT 'pending-review'`) ||
		!strings.Contains(ddl[0], `DEFAULT 'O''Reilly'`) || !strings.Contains(ddl[0], `DEFAULT 0.00`) {
		t.Fatalf("Default 渲染不符: %v", ddl)
	}
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s 应 panic", name)
			}
		}()
		fn()
	}
	assertPanics("String(0)", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) { tbl.String("s", 0) })
	})
	assertPanics("Decimal 精度 0", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) { tbl.Decimal("d", 0, 0) })
	})
	assertPanics("Decimal scale>precision", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) { tbl.Decimal("d", 4, 5) })
	})
	assertPanics("AddColumn 分号", func() {
		(&schema.Builder{}).AddColumn("t", `"x" INT; DROP TABLE t`)
	})
}

func TestReviewColumnIndexUsesSafeIndexNaming(t *testing.T) {
	table := "public." + strings.Repeat("very_long_table_", 4)
	colA := strings.Repeat("column_alpha_", 4) + "a"
	colB := strings.Repeat("column_alpha_", 4) + "b"
	build := func(col string) string {
		ddl := schemaDDL(t, func(b *schema.Builder) {
			b.Create(table, func(tbl *schema.Table) {
				tbl.String(col, 16).Index()
			})
		})
		for _, s := range ddl {
			if strings.HasPrefix(s, "CREATE INDEX") {
				return s
			}
		}
		t.Fatalf("未生成列索引: %v", ddl)
		return ""
	}
	ia, ib := build(colA), build(colB)
	if ia == ib {
		t.Fatal("不同长列名的索引名不应碰撞")
	}
	for _, stmt := range []string{ia, ib} {
		if strings.Contains(stmt, "idx_public.") || strings.Contains(stmt, `"idx_public.`) {
			t.Fatalf("索引名未剥离 schema 前缀: %s", stmt)
		}
		if !strings.Contains(stmt, `ON "public".`+`"`+strings.Repeat("very_long_table_", 4)+`"`) {
			t.Fatalf("索引 ON 表名不符: %s", stmt)
		}
	}
}
