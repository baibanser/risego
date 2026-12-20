package migrate_test

import (
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/baibanser/risego/v2/schema"
)

type checksumMig struct {
	extra string
}

func (checksumMig) Name() string { return "0001_checksum_demo" }
func (m checksumMig) Up(b *schema.Builder) error {
	b.Create("chk_demo", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 32)
		if m.extra != "" {
			t.String(m.extra, 32)
		}
	})
	return nil
}
func (checksumMig) Down(b *schema.Builder) error {
	b.DropTable("chk_demo")
	return nil
}

func TestPGMigrationChecksumRecordedAndVerified(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)

	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("首次迁移: %v", err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT checksum FROM "rise_migrations" WHERE name = '0001_checksum_demo'`)
	if err != nil || len(rows) != 1 {
		t.Fatalf("读取 checksum: %v %v", err, rows)
	}
	sum, _ := rows[0]["checksum"].(string)
	if sum == "" {
		t.Fatal("应用迁移后应写入非空 checksum")
	}

	// 已应用迁移内容变更：checksum 不匹配必须拒绝（conflict），不得重新执行 DDL。
	changed := checksumMig{extra: "new_col"}
	err = r.Migrate(ctx, []migrate.Migration{changed})
	if !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("迁移内容变更应返回 conflict，实际: %v", err)
	}

	// 兼容 v1.7.8 旧版本表：checksum 为 NULL 时首次校验应回填。
	if _, err := db.Raw(ctx, `UPDATE "rise_migrations" SET checksum = NULL WHERE name = '0001_checksum_demo'`); err != nil {
		t.Fatal(err)
	}
	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("旧版本无 checksum 应回填并继续: %v", err)
	}
	rows, _ = db.QueryRaw(ctx, `SELECT checksum FROM "rise_migrations" WHERE name = '0001_checksum_demo'`)
	if len(rows) != 1 {
		t.Fatalf("回填查询失败: %v", rows)
	}
	if v, _ := rows[0]["checksum"].(string); v != sum {
		t.Fatalf("回填 checksum=%q，期望 %q", v, sum)
	}
}

type prebuildOKMig struct{}

func (prebuildOKMig) Name() string { return "0001_prebuild_ok" }
func (prebuildOKMig) Up(b *schema.Builder) error {
	b.Create("prebuild_ok", func(t *schema.Table) {
		t.BigIncrements("id")
	})
	return nil
}
func (prebuildOKMig) Down(b *schema.Builder) error { return nil }

type prebuildBadMig struct{}

func (prebuildBadMig) Name() string { return "0002_prebuild_bad" }
func (prebuildBadMig) Up(b *schema.Builder) error {
	return errors.New("boom-build")
}
func (prebuildBadMig) Down(b *schema.Builder) error { return nil }

// v1.7.9：待执行迁移中任一 Up 构建失败时，任何前序迁移都不得执行 DDL/写版本表。
func TestPGMigrationPrebuildsAllBeforeDDL(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)
	err := r.Migrate(ctx, []migrate.Migration{prebuildOKMig{}, prebuildBadMig{}})
	if err == nil {
		t.Fatal("后续迁移构建失败应返回错误")
	}
	// 前序迁移表不得存在（说明在全部构建通过前没有执行 DDL）。
	rows, qerr := db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'prebuild_ok'`)
	if qerr != nil {
		t.Fatal(qerr)
	}
	if len(rows) != 0 {
		t.Fatalf("构建失败前不应执行前序迁移 DDL: %v", rows)
	}
	// 至少确认版本表存在且没有迁移记录写入。
	if rows2, qerr2 := db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'rise_migrations'`); qerr2 == nil && len(rows2) > 0 {
		mm, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM "rise_migrations"`)
		if err != nil {
			t.Fatal(err)
		}
		if len(mm) > 0 {
			if n, ok := mm[0]["n"].(int64); ok && n != 0 {
				t.Fatalf("失败批次不应写入版本记录: %v", mm)
			}
		}
	}
}

// v1.7.9：旧版本表（无 checksum 列）通过 ensureChecksumColumn 自动补列并可继续迁移；
// Runner.WithLockTimeout 在非 PG 分支生效；破坏性迁移门禁与回滚边界。
func TestPGLegacyTableAndRunnerOptions(t *testing.T) {
	ctx, db := openMigrateDB(t)
	// 创建 v1.7.8 及更早版本表结构（无 checksum）。
	if _, err := db.Raw(ctx, `CREATE TABLE "rise_migrations" (
  "version" BIGSERIAL PRIMARY KEY,
  "name" VARCHAR(255) NOT NULL UNIQUE,
  "batch" BIGINT NOT NULL,
  "applied_at" TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	r := migrate.NewRunner(db, nil).WithLockTimeout(time.Second)
	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("旧表补列后迁移应成功: %v", err)
	}
	// 插入一条 checksum 为 NULL 的已应用记录模拟旧数据，调用 Status/Migrate 应回填。
	if _, err := db.Raw(ctx, `UPDATE "rise_migrations" SET checksum = NULL`); err != nil {
		t.Fatal(err)
	}
	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("旧记录回填应成功: %v", err)
	}
	rows, _ := db.QueryRaw(ctx, `SELECT checksum FROM "rise_migrations" WHERE name = '0001_checksum_demo'`)
	if len(rows) != 1 {
		t.Fatalf("查询版本表失败: %v", rows)
	}
	if v, _ := rows[0]["checksum"].(string); v == "" {
		t.Fatal("旧记录 checksum 应已回填")
	}

	// Rollback 参数/未知迁移边界。
	if err := r.Rollback(ctx, []migrate.Migration{checksumMig{}}, 0); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("step<=0 应 invalid: %v", err)
	}
	if err := r.Rollback(ctx, nil, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("未知迁移应 conflict: %v", err)
	}
	// Fresh 在 checksum 已回填场景可重跑。
	if err := r.Fresh(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("Fresh: %v", err)
	}
}

type destructiveMig struct{}

func (destructiveMig) Name() string { return "0001_cleanup_destructive" }
func (destructiveMig) Up(b *schema.Builder) error {
	b.Create("destr_t", func(t *schema.Table) { t.BigIncrements("id") })
	return nil
}
func (destructiveMig) Down(b *schema.Builder) error { return nil }

func TestPGDestructiveGate(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)
	if err := r.Migrate(ctx, []migrate.Migration{destructiveMig{}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("破坏性迁移默认应 conflict: %v", err)
	}
	if err := r.Migrate(ctx, []migrate.Migration{destructiveMig{}}, migrate.AllowDestructive()); err != nil {
		t.Fatalf("AllowDestructive 后应通过: %v", err)
	}
}

// v1.7.11 P2-06：重复/空名称、未知已应用迁移与回滚前 checksum 校验。
func TestPGMigrationListAndRollbackValidation(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)

	// 重复名称在构建/加锁前拒绝。
	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}, checksumMig{}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复迁移名应 conflict: %v", err)
	}
	// 空名称拒绝。
	if err := r.Migrate(ctx, []migrate.Migration{emptyNameMig{}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空迁移名应 invalid: %v", err)
	}

	if err := r.Migrate(ctx, []migrate.Migration{checksumMig{}}); err != nil {
		t.Fatalf("应用 checksumMig: %v", err)
	}
	// 已应用但不在当前清单：不得静默忽略，也不得执行新迁移 DDL。
	if err := r.Migrate(ctx, []migrate.Migration{prebuildOKMig{}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("未知已应用迁移应 conflict: %v", err)
	}
	rows, _ := db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name = 'prebuild_ok'`)
	if len(rows) != 0 {
		t.Fatalf("未知已应用迁移检查失败前不应执行新迁移 DDL: %v", rows)
	}

	// 回滚前检查迁移内容变化（checksum 不一致）必须拒绝，不得执行 Down。
	if err := r.Rollback(ctx, []migrate.Migration{checksumMig{extra: "changed"}}, 1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("回滚 checksum 不一致应 conflict: %v", err)
	}
	exists, qerr := db.QueryRaw(ctx, `SELECT table_name FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name = 'chk_demo'`)
	if qerr != nil || len(exists) == 0 {
		t.Fatalf("checksum 校验失败不应执行 Down（chk_demo 应存在）: %v %v", exists, qerr)
	}
	// 内容一致的回滚正常执行。
	if err := r.Rollback(ctx, []migrate.Migration{checksumMig{}}, 1); err != nil {
		t.Fatalf("正常回滚失败: %v", err)
	}
}

type emptyNameMig struct{}

func (emptyNameMig) Name() string                 { return "" }
func (emptyNameMig) Up(b *schema.Builder) error   { return nil }
func (emptyNameMig) Down(b *schema.Builder) error { return nil }
