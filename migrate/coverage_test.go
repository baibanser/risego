package migrate_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

type irreversibleCoverMig struct{}

func (irreversibleCoverMig) Name() string { return "0009_irreversible_cover" }
func (irreversibleCoverMig) Up(b *schema.Builder) error {
	b.Create("irrev_cover", func(t *schema.Table) { t.BigIncrements("id") })
	return nil
}
func (irreversibleCoverMig) Down(b *schema.Builder) error { return nil }
func (irreversibleCoverMig) Irreversible() bool           { return true }

type badDownCoverMig struct{}

func (badDownCoverMig) Name() string { return "0010_bad_down_cover" }
func (badDownCoverMig) Up(b *schema.Builder) error {
	b.Create("bad_down_cover", func(t *schema.Table) { t.BigIncrements("id") })
	return nil
}
func (badDownCoverMig) Down(b *schema.Builder) error { return errors.New("down build failed") }

type badSQLCoverMig struct{}

func (badSQLCoverMig) Name() string { return "0011_bad_sql_cover" }
func (badSQLCoverMig) Up(b *schema.Builder) error {
	b.Raw(`CREATE TABLE "bad_sql_cover" (id INTEGER NOT NULL, id INTEGER)`)
	return nil
}
func (badSQLCoverMig) Down(b *schema.Builder) error { return nil }

// v1.7.11：迁移状态/回滚/Fresh/校验/错误的真实 PG 分支覆盖（无 integration tag，testpg 在 -short 跳过）。
func TestCoverMigrateStatusRollbackFreshBranches(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)

	// 空 schema：Status 自动建版本表并返回 pending。
	rows, err := r.Status(ctx, []migrate.Migration{createUserMig{}, addEmailMig{}})
	if err != nil || len(rows) != 2 || rows[0].Applied || rows[1].Applied {
		t.Fatalf("空库 Status 应为 pending: %+v err=%v", rows, err)
	}
	// 空清单迁移与无可回滚时 Rollback 幂等返回。
	if err := r.Migrate(ctx, nil); err != nil {
		t.Fatalf("空清单 Migrate: %v", err)
	}
	if err := r.Rollback(ctx, nil, 1); err != nil {
		t.Fatalf("无可回滚 Rollback: %v", err)
	}
	// 非法清单分支。
	if err := r.Migrate(ctx, []migrate.Migration{nil}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil 迁移应 invalid: %v", err)
	}
	if err := r.Rollback(ctx, []migrate.Migration{nil}, 1); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Rollback nil 迁移应 invalid: %v", err)
	}
	if err := r.Fresh(ctx, []migrate.Migration{nil}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Fresh nil 迁移应 invalid: %v", err)
	}

	ms := []migrate.Migration{createUserMig{}, addEmailMig{}}
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	rows, err = r.Status(ctx, ms)
	if err != nil || len(rows) != 2 || !rows[0].Applied || rows[0].AppliedAt == "" {
		t.Fatalf("已应用 Status 不符: %+v err=%v", rows, err)
	}
	// step>1 覆盖批次循环耗尽分支。
	if err := r.Rollback(ctx, ms, 2); err != nil {
		t.Fatalf("Rollback step=2 批次耗尽应成功: %v", err)
	}

	// Fresh 未知已应用迁移（清单不含已应用项）。
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatal(err)
	}
	if err := r.Fresh(ctx, []migrate.Migration{createUserMig{}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("Fresh 未知已应用迁移应 conflict: %v", err)
	}
	// Rollback 清单不含已应用项。
	if err := r.Rollback(ctx, []migrate.Migration{createUserMig{}}, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("Rollback 未知迁移应 conflict: %v", err)
	}

	// 清理此前已应用迁移，避免后续独立场景触发未知已应用冲突。
	if err := r.Rollback(ctx, ms, 1); err != nil {
		t.Fatalf("清理回滚: %v", err)
	}

	// 不可逆迁移：Rollback / Fresh 均拒绝（独立 schema 避免版本表残留）。
	ctx2, db2 := openMigrateDB(t)
	r2 := migrate.NewRunner(db2, nil)
	irr := irreversibleCoverMig{}
	if err := r2.Migrate(ctx2, []migrate.Migration{irr}); err != nil {
		t.Fatal(err)
	}
	if err := r2.Rollback(ctx2, []migrate.Migration{irr}, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("不可逆 Rollback 应 conflict: %v", err)
	}
	if err := r2.Fresh(ctx2, []migrate.Migration{irr}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("不可逆 Fresh 应 conflict: %v", err)
	}

	// Down 构建失败：待应用迁移必须能构建双向 checksum，因此 Migrate 在执行任何 DDL 前拒绝。
	ctx3, db3 := openMigrateDB(t)
	r3 := migrate.NewRunner(db3, nil)
	badDown := badDownCoverMig{}
	if err := r3.Migrate(ctx3, []migrate.Migration{badDown}); err == nil {
		t.Fatal("Down 构建失败应拒绝迁移")
	}

	// Up SQL 执行失败（DDL 错误）→ 事务回滚并返回错误。
	ctx4, db4 := openMigrateDB(t)
	r4 := migrate.NewRunner(db4, nil)
	if err := r4.Migrate(ctx4, []migrate.Migration{badSQLCoverMig{}}); err == nil {
		t.Fatal("非法 DDL 应导致 Migrate 失败")
	}
}

// v1.7.11：已应用内容变化时 Rollback/Fresh 拒绝；空 checksum 旧记录兼容回滚。
func TestCoverMigrateChecksumAndFreshMismatch(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)
	m := checksumMig{}
	if err := r.Migrate(ctx, []migrate.Migration{m}); err != nil {
		t.Fatal(err)
	}
	// Fresh 内容变化必须拒绝（不得执行 Down）。
	if err := r.Fresh(ctx, []migrate.Migration{checksumMig{extra: "changed"}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("Fresh checksum 不一致应 conflict: %v", err)
	}
	// 旧数据 checksum 置空：默认拒绝（无法校验 Down）；显式 AllowLegacyChecksum 才放行。
	if _, err := db.Raw(ctx, `UPDATE "rise_migrations" SET checksum = NULL WHERE name = $1`, m.Name()); err != nil {
		t.Fatal(err)
	}
	if err := r.Rollback(ctx, []migrate.Migration{m}, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧空 checksum 默认应 conflict: %v", err)
	}
	if err := r.RollbackWithOptions(ctx, []migrate.Migration{m}, 1, migrate.AllowLegacyChecksum()); err != nil {
		t.Fatalf("显式 AllowLegacyChecksum 应放行: %v", err)
	}
}

// v1.7.11：锁等待超时路径（同进程持锁，短 WithLockTimeout）。
func TestCoverMigrateLockTimeout(t *testing.T) {
	ctx, db := openMigrateDB(t)
	conn, err := db.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	const advisoryKey = int64(0x72697365) // 与 migrate 内部固定键一致
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisoryKey); err != nil {
		t.Fatalf("持锁失败: %v", err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", advisoryKey) }()

	r := migrate.NewRunner(db, nil).WithLockTimeout(120 * time.Millisecond)
	start := time.Now()
	err = r.Migrate(ctx, []migrate.Migration{checksumMig{}})
	if !errors.Is(err, errs.ErrTimeout) {
		t.Fatalf("持锁期间应返回 timeout，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("锁等待超时耗时过长: %v", elapsed)
	}
}

// v1.7.11：连接池已关闭时的迁移错误路径（withAdvisoryLock Acquire 失败等）。
func TestCoverMigrateClosedDBError(t *testing.T) {
	ctx, db := openMigrateDB(t)
	db.Close()
	r := migrate.NewRunner(db, nil)
	if _, err := r.Status(ctx, []migrate.Migration{checksumMig{}}); err == nil {
		t.Fatal("已关闭连接池 Status 应返回错误")
	}
	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err == nil {
		t.Fatal("已关闭连接池 Migrate 应返回错误")
	}
}
