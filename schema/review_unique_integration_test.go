package schema_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/schema"
)

func TestReviewNullableUniqueEnforcedByPostgres(t *testing.T) {
	ctx := t.Context()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	b := &schema.Builder{}
	b.Create("review_unique_table", func(tbl *schema.Table) {
		tbl.BigIncrements("id")
		tbl.String("email", 64).Nullable().Unique()
	})
	for _, ddl := range b.Statements() {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("执行 DDL 失败: %v\n%s", err, ddl)
		}
	}
	_, _ = db.Exec(ctx, `INSERT INTO review_unique_table (email) VALUES ('same@example.com')`)
	if _, err := db.Exec(ctx, `INSERT INTO review_unique_table (email) VALUES ('same@example.com')`); !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("Nullable().Unique() 应生成唯一约束，第二次插入错误: %v", err)
	}
}
