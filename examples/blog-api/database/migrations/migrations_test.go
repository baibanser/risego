package migrations_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/migrate"
)

// v1.7.11 P3：官方 blog-api 迁移烟雾测试（隔离 schema；testing.Short 自动跳过）。
func TestBlogAPIMigrationsSmoke(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	r := migrate.NewRunner(db, nil)
	ms := migrations.All()
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	tables, err := db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name IN ('user', 'post', 'comment') ORDER BY table_name`)
	if err != nil || len(tables) != 3 {
		t.Fatalf("迁移后应有 user/post/comment 表: %v err=%v", tables, err)
	}
	st, err := r.Status(ctx, ms)
	if err != nil || len(st) != 4 {
		t.Fatalf("迁移清单应有 4 条: %+v err=%v", st, err)
	}
	for i, row := range st {
		if !row.Applied {
			t.Fatalf("第 %d 条迁移未应用: %+v", i, row)
		}
	}
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	tables, err = db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name IN ('user', 'post', 'comment')`)
	if err != nil || len(tables) != 0 {
		t.Fatalf("回滚后 user/post/comment 应删除: %v err=%v", tables, err)
	}
}
