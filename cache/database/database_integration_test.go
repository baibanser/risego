//go:build integration

// cache/database 的 PG 集成口径（Q3）：SQLite 单测不覆盖 PG 分支，
// Incr 的 bytea↔十进制文本转换与 TTL 语义需真库验证。
package database_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	cachedatabase "github.com/baibanser/risego/cache/database"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

func pgCacheStore(t *testing.T) (context.Context, *cachedatabase.Store) {
	t.Helper()
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("本地无 RISEGO_TEST_PG_DSN（CI 由 integration job 注入）")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Skipf("PG 不可用: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(func() { db.Close() })
	s := cachedatabase.New(db)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `DELETE FROM "rise_cache" WHERE key LIKE 'itest:%'`); err != nil {
		t.Fatal(err)
	}
	return ctx, s
}

// TestCacheDatabasePGIncrSemantics PG 分支：累加、保留 TTL、过期后从 0 起算。
func TestCacheDatabasePGIncrSemantics(t *testing.T) {
	ctx, s := pgCacheStore(t)
	const key = "itest:incr"
	if err := s.Set(ctx, key, []byte("5"), 2*time.Second); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if n, err := s.Incr(ctx, key, 1); err != nil || n != 6 {
		t.Fatalf("Incr=%d,%v want 6", n, err)
	}
	if n, err := s.Incr(ctx, key, 1); err != nil || n != 7 {
		t.Fatalf("Incr=%d,%v want 7", n, err)
	}
	time.Sleep(2100 * time.Millisecond) // 越过 TTL（2s 窗口避免 CI 慢机器竞态）：Incr 必须保留 TTL
	if _, err := s.Get(ctx, key); !errors.Is(err, errs.ErrMiss) {
		t.Fatalf("Incr 后 TTL 应保留，过期应 ErrMiss: %v", err)
	}
	if n, err := s.Incr(ctx, key, 2); err != nil || n != 2 {
		t.Fatalf("过期键 Incr=%d,%v want 2", n, err)
	}
	if v, err := s.Get(ctx, key); err != nil || string(v) != "2" {
		t.Fatalf("新键读回=%q,%v want \"2\"", v, err)
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := s.Incr(ctx, key, 1); err != nil || n != 3 {
		t.Fatalf("新键应持续累加=%d,%v want 3", n, err)
	}
}
