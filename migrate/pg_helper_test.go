package migrate_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/internal/testpg"
)

func openMigrateDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	return ctx, db
}
