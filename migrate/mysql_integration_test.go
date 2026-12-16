//go:build integration

// MySQL migrate 集成（ADR-012 §6：GET_LOCK 互斥 + 方言版本表）。
package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	mysqladapter "github.com/baibanser/risego/database/mysql"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/migrate"
	"github.com/baibanser/risego/schema"
)

func mysqlDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("未设置 RISEGO_TEST_MYSQL_DSN")
	}
	db, err := mysqladapter.Open(dsn)
	if err != nil {
		t.Skipf("MySQL 不可用: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return ctx, db
}

// cleanupMySQLMigration 清理独立测试用的版本记录与表，防止共享测试库状态污染。
func cleanupMySQLMigration(t *testing.T, ctx context.Context, db *database.DB, name, table string) {
	t.Helper()
	cleanup := func() {
		_, _ = db.Raw(ctx, "DROP TABLE IF EXISTS `"+table+"`")
		_, _ = db.Raw(ctx, "DELETE FROM `rise_migrations` WHERE name = ?", name)
	}
	cleanup()
	t.Cleanup(cleanup)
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
	// v1.7.9：checksum 列已写入（旧表自动补列）。
	cr, err := db.QueryRaw(ctx, "SELECT checksum FROM `rise_migrations` WHERE name = ?", "0001_create_my_mig_user")
	if err != nil || len(cr) != 1 {
		t.Fatalf("读取 checksum: %v %v", err, cr)
	}
	if v, _ := cr[0]["checksum"].(string); v == "" {
		t.Fatalf("MySQL 迁移 checksum 应非空: %v", cr)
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

	// F-01：Fresh 必须单次 GET_LOCK 内完成回滚+重跑，不得等待内层锁 30s 超时
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Fresh 前 Migrate: %v", err)
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := r.Fresh(fctx, ms); err != nil {
		t.Fatalf("Fresh（不应重入 GET_LOCK）: %v", err)
	}
	rows, err = r.Status(ctx, ms)
	if err != nil || len(rows) != 1 || !rows[0].Applied {
		t.Fatalf("Fresh 后 Status: %v %+v", err, rows)
	}
}

// v1.7.9：已应用迁移 checksum 被篡改/内容变化时，MySQL 同样返回 conflict 且不重跑 DDL。
type mysqlChecksumMig struct{}

func (mysqlChecksumMig) Name() string { return "0002_my_checksum_guard" }
func (mysqlChecksumMig) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).Create("my_checksum_guard", func(t *schema.Table) {
		t.BigIncrements("id")
	})
	return nil
}
func (mysqlChecksumMig) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).DropTable("my_checksum_guard")
	return nil
}

func TestMySQLMigrationChecksumConflict(t *testing.T) {
	ctx, db := mysqlDB(t)
	const name, table = "0002_my_checksum_guard", "my_checksum_guard"
	cleanupMySQLMigration(t, ctx, db, name, table)
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{mysqlChecksumMig{}}
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := db.Raw(ctx, "UPDATE `rise_migrations` SET checksum = ? WHERE name = ?", "tampered", name); err != nil {
		t.Fatalf("篡改 checksum: %v", err)
	}
	err := r.Migrate(ctx, ms)
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("checksum 不一致应返回 conflict，实际: %v", err)
	}
}

// v1.7.9：MySQL DDL 隐式提交无法随事务回滚；部分失败后版本表无记录但表可能残留，
// 使用幂等 DDL 按同一迁移名重试可恢复并最终记录版本。
type mysqlPartialMig struct{ fail bool }

func (mysqlPartialMig) Name() string { return "0003_my_partial_recovery" }
func (m mysqlPartialMig) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL)
	b.Raw("CREATE TABLE IF NOT EXISTS `my_partial_recovery` (id BIGINT PRIMARY KEY)")
	if m.fail {
		b.Raw("THIS IS NOT VALID SQL")
	}
	return nil
}
func (mysqlPartialMig) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL)
	b.Raw("DROP TABLE IF EXISTS `my_partial_recovery`")
	return nil
}

func mysqlTableExists(t *testing.T, ctx context.Context, db *database.DB, table string) bool {
	t.Helper()
	rows, err := db.QueryRaw(ctx,
		"SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", table)
	if err != nil {
		t.Fatalf("查询 information_schema: %v", err)
	}
	return len(rows) == 1
}

func TestMySQLMigrationPartialDDLRecovery(t *testing.T) {
	ctx, db := mysqlDB(t)
	const name, table = "0003_my_partial_recovery", "my_partial_recovery"
	cleanupMySQLMigration(t, ctx, db, name, table)
	r := migrate.NewRunner(db, nil)

	if err := r.Migrate(ctx, []migrate.Migration{mysqlPartialMig{fail: true}}); err == nil {
		t.Fatal("第二条非法 SQL 应返回错误")
	}
	if !mysqlTableExists(t, ctx, db, table) {
		t.Fatal("MySQL DDL 隐式提交后首条 CREATE TABLE 应残留")
	}
	vr, err := db.QueryRaw(ctx, "SELECT name FROM `rise_migrations` WHERE name = ?", name)
	if err != nil {
		t.Fatalf("查询版本表: %v", err)
	}
	if len(vr) != 0 {
		t.Fatalf("失败迁移不应写入版本记录: %v", vr)
	}

	// 运维修复：保留已建表，按幂等 DDL 重试迁移并记录版本。
	if err := r.Migrate(ctx, []migrate.Migration{mysqlPartialMig{fail: false}}); err != nil {
		t.Fatalf("幂等重试恢复失败: %v", err)
	}
	vr, err = db.QueryRaw(ctx, "SELECT name FROM `rise_migrations` WHERE name = ?", name)
	if err != nil || len(vr) != 1 {
		t.Fatalf("恢复后应写入版本记录: %v %v", err, vr)
	}
}

// v1.7.9：GET_LOCK 被占用时，Runner.WithLockTimeout 应返回 timeout 而不是无限等待。
func TestMySQLMigrationLockTimeout(t *testing.T) {
	ctx, db := mysqlDB(t)
	dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN")
	raw, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open raw mysql: %v", err)
	}
	defer raw.Close()
	conn, err := raw.Conn(ctx)
	if err != nil {
		t.Fatalf("获取锁连接: %v", err)
	}
	defer conn.Close()
	var got int64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK('risego_migrate', 0)").Scan(&got); err != nil || got != 1 {
		t.Fatalf("持有 GET_LOCK 失败: got=%d err=%v", got, err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT RELEASE_LOCK('risego_migrate')")
	}()

	start := time.Now()
	err = migrate.NewRunner(db, nil).WithLockTimeout(150*time.Millisecond).Migrate(ctx, nil)
	if !errors.Is(err, errs.ErrTimeout) {
		t.Fatalf("锁被占用应返回 timeout，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("锁等待超时过长: %v", elapsed)
	}
}

// v1.7.9：多 Runner 并发迁移由 GET_LOCK 串行化，最终仅应用一次且两者均成功。
type mysqlConcurrentMig struct{}

func (mysqlConcurrentMig) Name() string { return "0004_my_concurrent" }
func (mysqlConcurrentMig) Up(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).Create("my_concurrent", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 32)
	})
	return nil
}
func (mysqlConcurrentMig) Down(b *schema.Builder) error {
	b.WithDialect(database.DialectMySQL).DropTable("my_concurrent")
	return nil
}

func TestMySQLMigrationConcurrent(t *testing.T) {
	ctx, db := mysqlDB(t)
	const name, table = "0004_my_concurrent", "my_concurrent"
	cleanupMySQLMigration(t, ctx, db, name, table)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ms := []migrate.Migration{mysqlConcurrentMig{}}
	start := make(chan struct{})
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		r := migrate.NewRunner(db, nil)
		go func() {
			<-start
			errCh <- r.Migrate(ctx, ms)
		}()
	}
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("并发迁移应成功: %v", err)
		}
	}
	rows, err := db.QueryRaw(ctx, "SELECT name FROM `rise_migrations` WHERE name = ?", name)
	if err != nil || len(rows) != 1 {
		t.Fatalf("并发迁移后版本记录应唯一: %v %v", err, rows)
	}
	if !mysqlTableExists(t, ctx, db, table) {
		t.Fatal("并发迁移后表应存在")
	}
}
