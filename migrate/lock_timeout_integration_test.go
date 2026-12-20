//go:build integration

package migrate

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// v1.7.9：PG advisory lock 等待超时参数化（只约束拿锁阶段）。
func TestPGMigrationLockTimeout(t *testing.T) {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("未设置 RISEGO_TEST_PG_DSN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisoryKey); err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", advisoryKey) }()

	r := NewRunner(db, nil).WithLockTimeout(150 * time.Millisecond)
	start := time.Now()
	err = r.Migrate(ctx, nil)
	if err == nil {
		t.Fatal("持锁期间应超时失败")
	}
	if !errors.Is(err, errs.ErrTimeout) {
		t.Fatalf("应返回 timeout 错误，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("锁等待超时过长: %v", elapsed)
	}
}
