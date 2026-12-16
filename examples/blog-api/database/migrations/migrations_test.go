package migrations_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/internal/testpg"
	"github.com/baibanser/risego/migrate"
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
WHERE table_schema = current_schema() AND table_name IN ('user', 'post') ORDER BY table_name`)
	if err != nil || len(tables) != 2 {
		t.Fatalf("迁移后应有 user/post 表: %v err=%v", tables, err)
	}
	st, err := r.Status(ctx, ms)
	if err != nil || len(st) != 2 || !st[0].Applied || !st[1].Applied {
		t.Fatalf("迁移状态应全部 applied: %+v err=%v", st, err)
	}
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	tables, err = db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name IN ('user', 'post')`)
	if err != nil || len(tables) != 0 {
		t.Fatalf("回滚后 user/post 应删除: %v err=%v", tables, err)
	}
}
