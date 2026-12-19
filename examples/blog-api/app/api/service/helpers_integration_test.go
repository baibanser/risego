//go:build integration

package service_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/examples/blog-api/database/migrations"
	"github.com/baibanser/risego/internal/testpg"
	"github.com/baibanser/risego/migrate"
)

func openBlogTestDB(t *testing.T) *database.DB {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	if err := migrate.NewRunner(db, nil).Migrate(ctx, migrations.All()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return db
}
