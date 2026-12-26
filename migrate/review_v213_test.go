package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
	"github.com/baibanser/risego/v2/migrate"
	"github.com/jackc/pgx/v5"
)

// M-01/P3-B：只读 Status 不被迁移排他锁阻塞，且 AppliedAt 为 UTC RFC3339。
func TestReviewV213StatusReadOnlyAndAppliedAtUTC(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)
	ms := []migrate.Migration{createUserMig{}}
	if err := r.Migrate(ctx, ms); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	conn, err := db.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(0x72697365)); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", int64(0x72697365))
		conn.Release()
	}()
	sctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	rows, err := r.Status(sctx, ms)
	if err != nil {
		t.Fatalf("持锁期间只读 Status 应成功（耗时 %s）: %v", time.Since(start), err)
	}
	if len(rows) != 1 || !rows[0].Applied || rows[0].AppliedAt == "" {
		t.Fatalf("Status 结果不符: %+v", rows)
	}
	parsed, err := time.Parse(time.RFC3339, rows[0].AppliedAt)
	if err != nil || !strings.HasSuffix(rows[0].AppliedAt, "Z") || parsed.Location() != time.UTC {
		t.Fatalf("AppliedAt 应为 UTC RFC3339，实际 %q err=%v", rows[0].AppliedAt, err)
	}
}

// M-01：版本表不存在时 Status 只读返回全部未应用，不创建版本表。
func TestReviewV213StatusMissingTableReadOnly(t *testing.T) {
	ctx, db := openMigrateDB(t)
	r := migrate.NewRunner(db, nil)
	rows, err := r.Status(ctx, []migrate.Migration{createUserMig{}})
	if err != nil || len(rows) != 1 || rows[0].Applied {
		t.Fatalf("缺表 Status 应全部未应用: %+v %v", rows, err)
	}
	tables, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'rise_migrations'`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := tables[0]["n"].(int64); n != 0 {
		t.Fatalf("只读 Status 不应创建版本表，实际表数=%d", n)
	}
}

func v213RandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// M-02：多段 search_path 下已有版本表所在 schema 不再被首段新建空表遮蔽。
func TestReviewV213MultiSearchPathSingleVersionTable(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过需要 PostgreSQL 的测试")
	}
	base := os.Getenv("RISEGO_TEST_PG_DSN")
	if base == "" {
		base = testpg.DefaultDSN
	}
	ctx := context.Background()
	schemaA := "rise_v213_a_" + v213RandHex(4)
	schemaB := "rise_v213_b_" + v213RandHex(4)
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("连接 PG: %v", err)
	}
	defer func() { _ = admin.Close(context.Background()) }()
	for _, s := range []string{schemaA, schemaB} {
		if _, err := admin.Exec(ctx, `CREATE SCHEMA "`+s+`"`); err != nil {
			t.Fatalf("创建 schema: %v", err)
		}
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		for _, s := range []string{schemaA, schemaB} {
			_, _ = c.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+s+`" CASCADE`)
		}
	})
	var dsn string
	if strings.Contains(base, "://") {
		u, err := url.Parse(base)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		q.Set("search_path", schemaA+","+schemaB)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn = base + " options='-c search_path=" + schemaA + "," + schemaB + "'"
	}
	if _, err := admin.Exec(ctx, `CREATE TABLE "`+schemaB+`".rise_migrations (
  version bigserial primary key, name varchar(255) unique not null, batch bigint not null,
  applied_at timestamptz not null default now(), checksum varchar(128))`); err != nil {
		t.Fatalf("创建 B 版本表: %v", err)
	}
	pool, err := database.Open(ctx, database.Options{DSN: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	db := database.New(pool)
	defer db.Close()
	if _, err := db.Raw(ctx, `INSERT INTO "`+schemaB+`".rise_migrations (name, batch, checksum) VALUES ('2026_01_init', 1, 'v2:dummy')`); err != nil {
		t.Fatal(err)
	}
	r := migrate.NewRunner(db, nil)
	_ = r.Migrate(ctx, nil) // 未知已应用记录返回 conflict，但 ensureTable 不得在 A 另建空表
	rows, err := db.QueryRaw(ctx, `SELECT table_schema AS s FROM information_schema.tables WHERE table_name = 'rise_migrations' AND table_schema IN ($1, $2) ORDER BY table_schema`, schemaA, schemaB)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["s"] != schemaB {
		t.Fatalf("A/B 中应仅保留 B 的版本表，实际: %v", rows)
	}
}
