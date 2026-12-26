package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/schema"
)

// 回归：ensureTable / ensureChecksumColumn 的错误分支显式返回（关闭连接池）。
func TestEnsureTableAndChecksumErrorsOnClosedDB(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	db.Close()
	if err := ensureTable(ctx, db); err == nil {
		t.Fatal("关闭连接池后 ensureTable 应返回错误")
	}
	if err := ensureChecksumColumn(ctx, db); err == nil {
		t.Fatal("关闭连接池后 ensureChecksumColumn 应返回错误")
	}
}

// 回归：ADR-099 新增选项与版本表 DDL（离线纯函数，不依赖真实 PG）。
func TestOptionsAndMigrationsTableDDL(t *testing.T) {
	r := NewRunner(nil, nil)
	if r.logger == nil || r.WithLockTimeout(3*time.Second).lockTimeout != 3*time.Second {
		t.Fatal("NewRunner/WithLockTimeout 未正确设置默认 logger 或锁超时")
	}
	var opts runnerOpts
	AllowDestructive()(&opts)
	AllowLegacyChecksum()(&opts)
	if !opts.allowDestructive || !opts.allowLegacyChecksum {
		t.Fatalf("选项未生效: %+v", opts)
	}
	stmts := migrationsTableDDL()
	if len(stmts) == 0 {
		t.Fatal("migrationsTableDDL 应返回建表语句")
	}
	ddl := strings.ToLower(stmts[0])
	if !strings.Contains(ddl, "rise_migrations") || !strings.Contains(ddl, "checksum") || !strings.Contains(ddl, "128") {
		t.Fatalf("版本表 DDL 缺少 rise_migrations/checksum(128): %s", stmts[0])
	}
}

type checksumGuardCoverMig struct{}

func (checksumGuardCoverMig) Name() string { return "0099_checksum_guard_cover" }
func (checksumGuardCoverMig) Up(b *schema.Builder) error {
	b.Create("checksum_guard_cover", func(t *schema.Table) { t.BigIncrements("id") })
	return nil
}
func (checksumGuardCoverMig) Down(b *schema.Builder) error {
	b.DropTable("checksum_guard_cover")
	return nil
}

type badUpBranchCoverMig struct{ checksumGuardCoverMig }

func (badUpBranchCoverMig) Up(*schema.Builder) error { return errors.New("up build failed") }

type badDownBranchCoverMig struct{ checksumGuardCoverMig }

func (badDownBranchCoverMig) Down(*schema.Builder) error { return errors.New("down build failed") }

// 回归：ADR-099 回滚前的 checksum 格式与双向校验拒绝分支（纯函数，无需真实 PG）。
func TestVerifyForRollbackChecksumGuards(t *testing.T) {
	r := NewRunner(nil, nil)
	m := checksumGuardCoverMig{}
	up, err := buildMigrationBranch(m, true)
	if err != nil {
		t.Fatal(err)
	}
	down, err := buildMigrationBranch(m, false)
	if err != nil {
		t.Fatal(err)
	}
	v2 := newMigrationChecksum(up, down)
	cases := []struct {
		name     string
		checksum string
		opts     runnerOpts
	}{
		{"unrecognized", "not-a-checksum", runnerOpts{}},
		{"legacy mismatch", strings.Repeat("0", 64), runnerOpts{allowLegacyChecksum: true}},
		{"v2 mismatch", "v2:" + strings.Repeat("0", 64), runnerOpts{}},
	}
	for _, tc := range cases {
		if _, err := r.verifyForRollback(m, appliedInfo{checksum: tc.checksum}, tc.opts); err == nil {
			t.Fatalf("%s 应拒绝回滚", tc.name)
		}
	}
	if _, err := r.verifyForRollback(m, appliedInfo{checksum: v2}, runnerOpts{}); err != nil {
		t.Fatalf("合法 v2 checksum 应通过: %v", err)
	}
	if _, err := r.validateRollbackRows([]appliedRow{{name: "unknown_migration", batch: 1}}, nil, nil, runnerOpts{}); err == nil {
		t.Fatal("未知已应用迁移应拒绝回滚")
	}
	legacyOpts := runnerOpts{allowLegacyChecksum: true}
	if _, err := r.verifyForRollback(badUpBranchCoverMig{}, appliedInfo{checksum: legacyChecksum(up)}, legacyOpts); err == nil {
		t.Fatal("Up 构建失败应拒绝回滚")
	}
	if _, err := r.verifyForRollback(badDownBranchCoverMig{}, appliedInfo{checksum: legacyChecksum(up)}, legacyOpts); err == nil {
		t.Fatal("Down 构建失败应拒绝回滚")
	}
}
