package database_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
)

// openTestDB 打开隔离 schema 的本地 PostgreSQL 测试库（testing.Short 自动跳过）。
func openTestDB(t *testing.T, opts ...database.DBOption) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool, opts...)
	t.Cleanup(db.Close)
	return ctx, db
}
