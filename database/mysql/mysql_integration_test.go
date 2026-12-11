//go:build integration

// MySQL 方言集成测试（ADR-012，testcontainers mysql:8；本地无 Docker 自动跳过）。
package mysql_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/mysql"
	"github.com/baibanser/risego/errs"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

func mysqlDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	if dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN"); dsn != "" {
		db, err := mysql.Open(dsn)
		if err != nil {
			t.Skipf("MySQL 不可用: %v", err)
		}
		return ctx, db
	}
	// testcontainers（CI 无预置 DSN 时自动起容器）
	tc, err := tcmysql.Run(ctx, "mysql:8.0",
		tcmysql.WithDatabase("risego"), tcmysql.WithUsername("risego"), tcmysql.WithPassword("risego"))
	if err != nil {
		t.Skipf("testcontainers MySQL 不可用（本地无 Docker）: %v", err)
	}
	t.Cleanup(func() { _ = tc.Terminate(ctx) })
	dsn, _ := tc.ConnectionString(ctx, "parseTime=true")
	db, err := mysql.Open(dsn)
	if err != nil {
		t.Skipf("MySQL 连接失败: %v", err)
	}
	return ctx, db
}

// QueryBuilder CRUD 平价：Where/Limit/Insert/Upsert(ON DUPLICATE KEY)/First/Value。
func TestMySQLQueryCRUD(t *testing.T) {
	ctx, db := mysqlDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mq_user` (\n"+
		"  id BIGINT AUTO_INCREMENT PRIMARY KEY,\n"+
		"  username VARCHAR(32) NOT NULL UNIQUE,\n"+
		"  status INT NOT NULL DEFAULT 1,\n"+
		"  meta JSON NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mq_user`")
	})

	// InsertGetID（经 IDInsertExecer）
	id, err := db.Table("mq_user").InsertGetID(ctx, map[string]any{"username": "tom"})
	if err != nil {
		t.Fatalf("InsertGetID: %v", err)
	}
	if id == 0 {
		t.Fatal("自增 ID 应回填")
	}

	// Upsert（ON DUPLICATE KEY UPDATE）
	if _, err := db.Table("mq_user").Upsert(ctx,
		map[string]any{"username": "tom", "status": 2}, []string{"username"}, []string{"status"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// First
	row, err := db.Table("mq_user").Where("username", "tom").First(ctx)
	if err != nil {
		t.Fatalf("First: %v", err)
	}
	if v, _ := row["status"].(int64); v != 2 {
		t.Fatalf("Upsert 后 status 应为 2: %+v", row)
	}

	// First 未命中 → ErrNotFound
	if _, err := db.Table("mq_user").Where("username", "nope").First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未命中应 ErrNotFound: %v", err)
	}

	// Value
	name, err := db.Table("mq_user").Where("id", id).Value(ctx, "username")
	if err != nil || name != "tom" {
		t.Fatalf("Value: %v %v", err, name)
	}
}
