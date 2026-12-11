//go:build integration

// MySQL migrate 集成（ADR-012 §6：GET_LOCK 互斥 + 方言版本表）。
package migrate_test

import (
	"context"
	"os"
	"testing"

	"github.com/baibanser/risego/database"
	mysqladapter "github.com/baibanser/risego/database/mysql"
	"github.com/baibanser/risego/migrate"
	"github.com/baibanser/risego/schema"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

func mysqlDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	if dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN"); dsn != "" {
		db, err := mysqladapter.Open(dsn)
		if err != nil {
			t.Skipf("MySQL 不可用: %v", err)
		}
		return ctx, db
	}
	tc, err := tcmysql.Run(ctx, "mysql:8.0",
		tcmysql.WithDatabase("risego"), tcmysql.WithUsername("risego"), tcmysql.WithPassword("risego"))
	if err != nil {
		t.Skipf("testcontainers MySQL 不可用（本地无 Docker）: %v", err)
	}
	t.Cleanup(func() { _ = tc.Terminate(ctx) })
	dsn, _ := tc.ConnectionString(ctx, "parseTime=true")
	db, err := mysqladapter.Open(dsn)
	if err != nil {
		t.Skipf("MySQL 连接失败: %v", err)
	}
	return ctx, db
}

type myMig struct{}

func (myMig) Name() string { return "0001_create_my_mig_user" }
func (myMig) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).Create("my_mig_user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}
func (myMig) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).DropTable("my_mig_user")
	return nil
}

func TestMySQLMigrateFlow(t *testing.T) {
	ctx, db := mysqlDB(t)
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{myMig{}}

	// 执行（GET_LOCK 互斥 + 方言版本表）
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// 幂等
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate 幂等: %v", err)
	}
	// Status
	rows, err := r.Status(ctx, ms)
	if err != nil || len(rows) != 1 || !rows[0].Applied {
		t.Fatalf("Status: %v %+v", err, rows)
	}
	// Rollback
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	rows, _ = r.Status(ctx, ms)
	if rows[0].Applied {
		t.Fatal("回滚后应未应用")
	}
}
