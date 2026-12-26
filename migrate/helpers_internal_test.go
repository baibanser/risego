package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/schema"
)

type stubMigration struct{ name string }

func (m stubMigration) Name() string               { return m.name }
func (m stubMigration) Up(*schema.Builder) error   { return nil }
func (m stubMigration) Down(*schema.Builder) error { return nil }

func TestChecksumHelpers(t *testing.T) {
	lower := strings.Repeat("a", 64)
	upper := strings.Repeat("A", 64)
	if !isHex64(lower) || !isHex64(upper) || isHex64(lower[:63]) || isHex64(strings.Repeat("g", 64)) {
		t.Fatal("isHex64 判定错误")
	}
	if !isLegacyChecksum(upper) || !isV2Checksum(checksumV2Prefix+lower) ||
		isV2Checksum(lower) || isV2Checksum(checksumV2Prefix+strings.Repeat("g", 64)) {
		t.Fatal("checksum 版本判定错误")
	}
}

func TestValidateMigrationListDeterministic(t *testing.T) {
	if err := validateMigrationList([]Migration{stubMigration{"0001_init"}, stubMigration{"0002_next"}}); err != nil {
		t.Fatalf("合法清单应通过: %v", err)
	}
	cases := []struct {
		name string
		ms   []Migration
		code string
	}{
		{"nil", []Migration{nil}, "invalid_argument"},
		{"empty", []Migration{stubMigration{"  "}}, "invalid_argument"},
		{"dup", []Migration{stubMigration{"0001_init"}, stubMigration{"0001_init"}}, "conflict"},
	}
	for _, tc := range cases {
		var ee *errs.Error
		if err := validateMigrationList(tc.ms); !errors.As(err, &ee) || ee.Code != tc.code {
			t.Fatalf("%s: 期望 %s，得到 %v", tc.name, tc.code, err)
		}
	}
}

func TestWaitLockCanceledErrAndBatchSQL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()
	var ee *errs.Error
	if err := waitLockCanceledErr(ctx, time.Now().Add(-time.Second)); !errors.As(err, &ee) || ee.Code != "timeout" || ee.Status != 504 {
		t.Fatalf("超时应映射 timeout/504，得到 %v", err)
	}
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if err := waitLockCanceledErr(cctx, time.Now()); !errors.As(err, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("取消应映射 client_closed/499，得到 %v", err)
	}
	if err := waitLockCanceledErr(context.Background(), time.Now()); !errors.As(err, &ee) || ee.Code != "client_closed" {
		t.Fatalf("无 ctx 错误应回退 client_closed，得到 %v", err)
	}
	if sql, err := batchSQL(); err != nil || !strings.Contains(sql, "rise_migrations") {
		t.Fatalf("batchSQL = %q, %v", sql, err)
	}
	if err := lockTimeoutErr(time.Second); !errors.As(err, &ee) || ee.Code != "timeout" {
		t.Fatalf("lockTimeoutErr 应为 timeout，得到 %v", err)
	}
	if err := checksumMismatchErr("0001_init"); !errors.As(err, &ee) || ee.Code != "conflict" {
		t.Fatalf("checksumMismatchErr 应为 conflict，得到 %v", err)
	}
	o := applyRunnerOptions([]Option{nil, AllowDestructive(), AllowLegacyChecksum()})
	if !o.allowDestructive || !o.allowLegacyChecksum {
		t.Fatalf("applyRunnerOptions 未应用选项: %+v", o)
	}
	if len(migrationsTableDDL()) == 0 || len(migrationsTableDDLFor("custom.rise_migrations")) == 0 {
		t.Fatal("migrationsTableDDL 应生成建表语句")
	}
	built, err := buildMigrationBranches(stubMigration{"0001_init"})
	if err != nil || !isV2Checksum(built.checksum) {
		t.Fatalf("buildMigrationBranches = %+v, %v", built, err)
	}
	if got := legacyChecksum(built.up); !isLegacyChecksum(got) {
		t.Fatalf("legacyChecksum = %q", got)
	}
}

// 回归：版本表解析/存在性/批次查询在关闭连接池后显式返回错误（ADR-100）。
func TestMigrateClosedDBErrorBranches(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	db := database.New(pool)
	db.Close()
	r := NewRunner(db, nil)
	if _, err := resolveMigrationsTable(ctx, db); err == nil {
		t.Fatal("关闭连接池后 resolveMigrationsTable 应返回错误")
	}
	if _, err := migrationsTableExists(ctx, db, "a.b.c"); err == nil {
		t.Fatal("三段表名应被 QuoteIdent 拒绝")
	}
	if _, err := migrationsTableExists(ctx, db, "public.rise_migrations"); err == nil {
		t.Fatal("关闭连接池后 migrationsTableExists 应返回错误")
	}
	if _, err := r.appliedDetailAt(ctx, "public.rise_migrations"); err == nil {
		t.Fatal("关闭连接池后 appliedDetailAt 应返回错误")
	}
	if _, err := r.currentBatch(ctx); err == nil {
		t.Fatal("关闭连接池后 currentBatch 应返回错误")
	}
	if _, err := r.Status(ctx, nil); err == nil {
		t.Fatal("关闭连接池后 Status 应返回错误")
	}
	if err := ensureTableAt(ctx, db, "public.rise_migrations"); err == nil {
		t.Fatal("关闭连接池后 ensureTableAt 应返回错误")
	}
}
