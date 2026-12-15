package database

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// releaseFailQuerier 在 RELEASE SAVEPOINT 时返回错误，验证 release 失败不合并回调。
type releaseFailQuerier struct{}

func (releaseFailQuerier) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unexpected query")
}

func (releaseFailQuerier) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	if strings.HasPrefix(sql, "RELEASE SAVEPOINT") {
		return pgconn.CommandTag{}, errors.New("release failed")
	}
	return pgconn.CommandTag{}, nil
}

// TX-02：Savepoint RELEASE 失败时，该层 OnCommit 回调不得合并到外层。
func TestTxNestedSavepointReleaseFailureDiscardsCallbacks(t *testing.T) {
	ctx := context.Background()
	tx := &Tx{q: releaseFailQuerier{}, depth: 1, logger: slog.Default(), dialect: DialectSQLite}
	outerFired := make(chan struct{})
	innerFired := make(chan struct{})
	tx.OnCommit(func() { close(outerFired) })

	err := tx.Transaction(ctx, func(ctx context.Context, inner *Tx) error {
		inner.OnCommit(func() { close(innerFired) })
		return nil
	})
	if err == nil {
		t.Fatal("RELEASE SAVEPOINT 失败应返回错误")
	}
	// 模拟根事务提交：只应执行根层（外层）回调。
	tx.fireOnCommit()
	select {
	case <-outerFired:
	case <-time.After(2 * time.Second):
		t.Fatal("外层回调应执行")
	}
	select {
	case <-innerFired:
		t.Fatal("RELEASE 失败的内层回调不得执行")
	default:
	}
}
