package schema_test

import (
	"testing"

	"github.com/baibanser/risego/v2/schema"
)

func TestRereviewSchemaColumnDotsRejected(t *testing.T) {
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatalf("%s 应 panic", name)
			}
		}()
		fn()
	}
	assertPanics("列名字段 a.b", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) { tbl.String("a.b", 10) })
	})
	assertPanics("Index 列 a.b", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) {
			tbl.BigIncrements("id")
			tbl.Index("a.b")
		})
	})
	assertPanics("PrimaryKey 列 a.b", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) {
			tbl.BigIncrements("id")
			tbl.PrimaryKey("a.b")
		})
	})
	assertPanics("ForeignKey 列 a.b", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) {
			tbl.BigIncrements("id")
			tbl.ForeignKey("a.b", "ref_t", "id")
		})
	})
	assertPanics("ForeignKey 引用列 a.b", func() {
		(&schema.Builder{}).Create("t", func(tbl *schema.Table) {
			tbl.BigIncrements("id")
			tbl.ForeignKey("id", "ref_t", "a.b")
		})
	})
	// 表名仍允许 schema.table。
	b := &schema.Builder{}
	b.Create("public.users", func(tbl *schema.Table) { tbl.BigIncrements("id") })
	if len(b.Statements()) != 1 {
		t.Fatalf("schema 限定表名不应被拒绝: %v", b.Statements())
	}
}
