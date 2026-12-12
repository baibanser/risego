package queue_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/queue"
)

// ---- v1.4.0 D：DispatchTx 单测（无 Docker；集成测试见 integration_test.go）----

type noopJob struct{}

func (noopJob) Name() string                     { return "noop" }
func (noopJob) Handle(ctx context.Context) error { return nil }

// TestDispatchTxSQLiteGuard 方言守卫：DispatchTx 仅支持 PG 事务（ADR-018），
// SQLite 事务下报 invalid_argument。
func TestDispatchTxSQLiteGuard(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/qtx.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		return queue.DispatchTx(ctx, tx, noopJob{})
	}); err == nil || !strings.Contains(err.Error(), "仅支持 PostgreSQL") {
		t.Fatalf("SQLite 事务应被守卫拒绝: %v", err)
	}
}

// TestDispatchTxNilArgs 参数守卫顺序：tx nil → job nil（方言守卫其后）。
func TestDispatchTxNilArgs(t *testing.T) {
	ctx := context.Background()
	if err := queue.DispatchTx(ctx, nil, noopJob{}); err == nil ||
		!strings.Contains(err.Error(), "tx 不能为 nil") {
		t.Fatalf("nil tx 应报错: %v", err)
	}
}
