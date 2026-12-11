package database_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
)

// ADR-014：非 pgx 后端事务单测（SQLite 全链路，无需 Docker/PG）。

func txDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/tx.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Raw(ctx, `CREATE TABLE IF NOT EXISTS "tx_t" (
  id INTEGER PRIMARY KEY AUTOINCREMENT, v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}

func countRows(t *testing.T, db *database.DB) int64 {
	t.Helper()
	n, err := db.Table("tx_t").Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// 提交后可见。
func TestTxCommitVisible(t *testing.T) {
	ctx, db := txDB(t)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, err := tx.Table("tx_t").Insert(ctx, map[string]any{"v": "a"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db); n != 1 {
		t.Fatalf("提交后应 1 行: %d", n)
	}
}

// 闭包返回 error → 回滚不可见。
func TestTxRollbackOnError(t *testing.T) {
	ctx, db := txDB(t)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_t").Insert(ctx, map[string]any{"v": "a"}); err != nil {
			return err
		}
		return errors.New("trigger rollback")
	})
	if err == nil {
		t.Fatal("闭包错误应向上返回")
	}
	if n := countRows(t, db); n != 0 {
		t.Fatalf("回滚后应 0 行: %d", n)
	}
}

// panic → 回滚后重抛。
func TestTxRollbackOnPanic(t *testing.T) {
	ctx, db := txDB(t)
	defer func() {
		if recover() == nil {
			t.Fatal("panic 应重抛")
		}
		if n := countRows(t, db); n != 0 {
			t.Fatalf("panic 回滚后应 0 行: %d", n)
		}
	}()
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, _ = tx.Table("tx_t").Insert(ctx, map[string]any{"v": "a"})
		panic("boom")
	})
}

// 嵌套 SAVEPOINT：内层回滚不影响外层提交内容（ADR-014 修复语义验证）。
func TestTxNestedSavepoint(t *testing.T) {
	ctx, db := txDB(t)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_t").Insert(ctx, map[string]any{"v": "outer"}); err != nil {
			return err
		}
		// 内层失败 → 仅内层回滚
		_ = tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			if _, err := inner.Table("tx_t").Insert(ctx, map[string]any{"v": "inner-rollback"}); err != nil {
				return err
			}
			return errors.New("inner fail")
		})
		// 内层成功 → 合并到外层
		if err := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			_, err := inner.Table("tx_t").Insert(ctx, map[string]any{"v": "inner-ok"})
			return err
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db); n != 2 {
		t.Fatalf("内层回滚+内层提交 → 应 2 行: %d", n)
	}
	rows, _ := db.Table("tx_t").NoLimit().Field("v").Get(context.Background())
	vals := map[string]bool{}
	for _, r := range rows {
		if v, ok := r["v"].(string); ok {
			vals[v] = true
		}
	}
	if vals["outer"] != true || vals["inner-ok"] != true || vals["inner-rollback"] == true {
		t.Fatalf("行内容不符: %v", vals)
	}
}

// OnCommit 钩子：提交后触发；回滚不触发（fireOnCommit 异步 → 原子计数防数据竞争）。
func TestTxOnCommit(t *testing.T) {
	ctx, db := txDB(t)
	var fired atomic.Int32
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { fired.Add(1) })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // fireOnCommit 异步
	if fired.Load() != 1 {
		t.Fatalf("提交后 OnCommit 应触发一次: %d", fired.Load())
	}
	// 回滚不触发
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { fired.Store(100) })
		return errors.New("rollback path")
	})
	if err == nil {
		t.Fatal("应回滚")
	}
	time.Sleep(50 * time.Millisecond)
	if fired.Load() != 1 {
		t.Fatalf("回滚路径 OnCommit 不应触发: %d", fired.Load())
	}
}

// TxGuard：事务闭包内误用 db → panic（既有语义，sqlite 适配器路径验证）。
// guard 在查询发出前触发，独立文件避免写锁干扰。
func TestTxGuardOnAdapter(t *testing.T) {
	ctx, db := txDB(t)
	gdb, err := sqlite.Open(t.TempDir()+"/guard.db", database.WithDebugTxGuard())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { gdb.Close() })
	defer func() {
		if recover() == nil {
			t.Fatal("TxGuard 应检测事务内误用 db")
		}
	}()
	_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		// 经 guard 开启的 db 在事务内操作 → panic
		_, _ = gdb.Table("tx_t").Where("id", 1).First(ctx)
		return nil
	})
}

// Isolation 选项在 sqlite 上不报错（忽略语义，ADR-014 §4）。
func TestTxIsolationIgnoredOnSQLite(t *testing.T) {
	ctx, db := txDB(t)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, err := tx.Table("tx_t").Insert(ctx, map[string]any{"v": "iso"})
		return err
	}, database.Isolation(database.RepeatableRead))
	if err != nil {
		t.Fatalf("隔离级别选项应被忽略: %v", err)
	}
	if n := countRows(t, db); n != 1 {
		t.Fatalf("提交后应 1 行: %d", n)
	}
}
