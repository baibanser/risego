package database_test

import (
	"testing"

	"github.com/baibanser/risego/v2/database"
)

// BenchmarkQueryBuilderBuild 构建 10 条件 SQL（总纲 §13.3：<3µs，<6 allocs）。
func BenchmarkQueryBuilderBuild(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sql, _, err := database.NewQueryBuilder("user").
			Field("id", "username", "email", "status").
			Where("status", 1).
			WhereIn("role", "admin", "staff").
			WhereLike("username", "%tom%").
			WhereBetween("age", 18, 60).
			WhereNotNull("deleted_at").
			Where("vip", true).
			WhereOr("age2", 30).
			OrderBy("id", database.Desc).
			Limit(10).
			Build()
		if err != nil {
			b.Fatal(err)
		}
		_ = sql
	}
}
