package migrate

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/internal/testpg"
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
