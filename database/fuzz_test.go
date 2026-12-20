package database_test

import (
	"testing"

	"github.com/baibanser/risego/v2/database"
)

// FuzzQueryBuilderBuild 确保任意标识符/绑定输入不会触发 panic 或生成非预期参数数量。
func FuzzQueryBuilderBuild(f *testing.F) {
	f.Add("user", "id", "1")
	f.Add(`bad"name`, "x", "")
	f.Add("schema.table", "a.b", "v")
	f.Fuzz(func(t *testing.T, table, col, val string) {
		b := database.NewQueryBuilder(table).
			Field(col, "id").
			Where(col, val).
			WhereIn("role", "a", "b").
			OrderBy("id", database.Asc).
			Limit(10)
		sql, args, err := b.Build()
		if err != nil {
			return
		}
		if sql == "" || len(args) < 1 {
			t.Fatalf("构建成功但 SQL/参数异常: sql=%q args=%v", sql, args)
		}
	})
}
