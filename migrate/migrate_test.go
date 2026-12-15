package migrate_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/migrate"
	"github.com/baibanser/risego/schema"
)

// sqlite 迁移文件（方言声明 DDL）。
type sqliteMig struct{}

func (sqliteMig) Name() string { return "0001_create_mig_user" }
func (sqliteMig) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectSQLite).Create("mig_user", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("username", 32).Unique()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	return nil
}
func (sqliteMig) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectSQLite).DropTable("mig_user")
	return nil
}

type sqliteMig2 struct{}

func (sqliteMig2) Name() string { return "0002_add_email_to_mig_user" }
func (sqliteMig2) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectSQLite).AddColumn("mig_user", `"email" VARCHAR(128)`)
	return nil
}
func (sqliteMig2) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectSQLite).Raw(`ALTER TABLE "mig_user" DROP COLUMN "email"`)
	return nil
}

// migrate SQLite 全流程（ADR-014：事务经适配器，无需 Docker/PG）。
func TestSQLiteMigrateFlow(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/mig.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{sqliteMig{}, sqliteMig2{}}

	// Migrate（GET 锁 no-op + 事务适配器 + 方言 DDL）
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// 表与列已建
	if _, err := db.Raw(ctx, `SELECT id, username, email FROM "mig_user" LIMIT 1`); err != nil {
		t.Fatalf("迁移后表/列应存在: %v", err)
	}
	// 幂等重跑
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate 幂等: %v", err)
	}

	// Status：两条均已应用，batch=1
	rows, err := r.Status(ctx, ms)
	if err != nil || len(rows) != 2 {
		t.Fatalf("Status: %v %+v", err, rows)
	}
	for _, row := range rows {
		if !row.Applied || row.Batch != 1 {
			t.Fatalf("迁移应 Applied batch=1: %+v", row)
		}
	}

	// Rollback step=1：两迁移同 batch=1，整批回滚（文档语义：按批次）——
	// 0002 Down 删 email 列、0001 Down DropTable
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if _, err := db.Raw(ctx, `SELECT email FROM "mig_user" LIMIT 1`); err == nil {
		t.Fatal("回滚后 mig_user 表应已被 0001 Down 删除")
	}
	rows, _ = r.Status(ctx, ms)
	for _, row := range rows {
		if row.Applied {
			t.Fatalf("整批回滚后应全部未应用: %+v", row)
		}
	}

	// 重新应用
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("重新应用: %v", err)
	}
}

// Fresh 在单次持锁内完成回滚+重跑（F-01 回归：不得重入迁移锁）。
func TestSQLiteFreshDoesNotReenterLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := sqlite.Open(t.TempDir() + "/fresh.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{sqliteMig{}, sqliteMig2{}}

	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := r.Fresh(ctx, ms); err != nil {
		t.Fatalf("Fresh（不应重入等待迁移锁）: %v", err)
	}
	if _, err := db.Raw(ctx, `SELECT id, username, email FROM "mig_user" LIMIT 1`); err != nil {
		t.Fatalf("Fresh 后表/列应重新建好: %v", err)
	}
	rows, err := r.Status(ctx, ms)
	if err != nil || len(rows) != 2 {
		t.Fatalf("Fresh 后 Status: %v %+v", err, rows)
	}
	for _, row := range rows {
		if !row.Applied {
			t.Fatalf("Fresh 后迁移应已重新应用: %+v", row)
		}
	}
}
