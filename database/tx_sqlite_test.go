package database_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
)

// ADR-014：非 pgx 后端事务单测（SQLite 全链路，无需 Docker/PG）。

func txDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	return txDBWithOptions(t)
}

func txDBWithOptions(t *testing.T, opts ...database.DBOption) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir()+"/tx.db", opts...)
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

// TX-01：单个 callback panic 不阻断后续 callback，按注册顺序执行且记录日志。
func TestTxOnCommitPanicIsolation(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	ctx, db := txDBWithOptions(t, database.WithLogger(logger))
	seq := make(chan int, 4)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { seq <- 1 })
		tx.OnCommit(func() { panic("boom") })
		tx.OnCommit(func() { seq <- 2 })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for len(got) < 2 {
		select {
		case v := <-seq:
			got = append(got, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("等待回调超时: %v", got)
		}
	}
	if got[0] != 1 || got[1] != 2 {
		t.Fatalf("回调顺序/隔离不符: %v", got)
	}
	if !strings.Contains(buf.String(), "OnCommit 回调 panic") || !strings.Contains(buf.String(), "boom") {
		t.Fatalf("panic 应记录日志: %q", buf.String())
	}

	// 中间 callback panic：前后 callback 均执行。
	seq2 := make(chan int, 4)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { seq2 <- 1 })
		tx.OnCommit(func() { seq2 <- 2; panic("middle boom") })
		tx.OnCommit(func() { seq2 <- 3 })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got2 := make([]int, 0, 3)
	for len(got2) < 3 {
		select {
		case v := <-seq2:
			got2 = append(got2, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("中间 panic 等待回调超时: %v", got2)
		}
	}
	if got2[0] != 1 || got2[1] != 2 || got2[2] != 3 {
		t.Fatalf("中间 callback panic 前后应均执行: %v", got2)
	}
}

// callback panic 与嵌套 Savepoint 组合：内层 panic 被隔离，后续回调与根回调均执行。
func TestTxOnCommitNestedPanicCombination(t *testing.T) {
	ctx, db := txDB(t)
	events := make(chan string, 4)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events <- "root" })
		return tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events <- "inner-panic"; panic("inner boom") })
			inner.OnCommit(func() { events <- "inner-after" })
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	got := waitEvents(t, events, 3)
	if got[0] != "root" || got[1] != "inner-panic" || got[2] != "inner-after" {
		t.Fatalf("嵌套 panic 组合顺序/隔离不符: %v", got)
	}
}

// TX-02：嵌套 Savepoint 成功释放合并回调；内层回滚丢弃该层回调。
func TestTxOnCommitSavepointSemantics(t *testing.T) {
	ctx, db := txDB(t)

	// 1) 内层提交 → 合并到外层，根提交按顺序执行 root、inner。
	events := make(chan string, 8)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events <- "root" })
		return tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events <- "inner-ok" })
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitEvents(t, events, 2); got[0] != "root" || got[1] != "inner-ok" {
		t.Fatalf("内层提交回调合并/顺序不符: %v", got)
	}

	// 2) 内层回滚 → 丢弃内层回调，根回调仍执行。
	events2 := make(chan string, 8)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events2 <- "root" })
		innerErr := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events2 <- "inner-rollback" })
			return errors.New("inner fail")
		})
		if innerErr == nil {
			return errors.New("内层应返回错误")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("捕获内层错误后外层提交: %v", err)
	}
	if got := waitEvents(t, events2, 1); got[0] != "root" {
		t.Fatalf("应只执行根回调: %v", got)
	}
	assertNoEvent(t, events2)

	// 3) 两层嵌套：最内层提交合并；再内层回滚丢弃。
	events3 := make(chan string, 8)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events3 <- "root" })
		if err := tx.Transaction(ctx, func(ctx context.Context, mid *database.Tx) error {
			mid.OnCommit(func() { events3 <- "mid" })
			return mid.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
				inner.OnCommit(func() { events3 <- "inner" })
				return nil
			})
		}); err != nil {
			return err
		}
		badErr := tx.Transaction(ctx, func(ctx context.Context, bad *database.Tx) error {
			bad.OnCommit(func() { events3 <- "bad" })
			return errors.New("bad inner fail")
		})
		if badErr == nil {
			return errors.New("坏内层应返回错误")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("两层嵌套外层应提交: %v", err)
	}
	got := waitEvents(t, events3, 3)
	if got[0] != "root" || got[1] != "mid" || got[2] != "inner" {
		t.Fatalf("两层嵌套回调合并/顺序不符: %v", got)
	}
	assertNoEvent(t, events3)

	// 4) 内层提交、外层回滚 → 全部丢弃。
	events4 := make(chan string, 8)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { events4 <- "root-rollback" })
		if err := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			inner.OnCommit(func() { events4 <- "inner-rollback" })
			return nil
		}); err != nil {
			return err
		}
		return errors.New("outer rollback")
	})
	if err == nil {
		t.Fatal("外层应回滚")
	}
	assertNoEvent(t, events4)
}

func waitEvents(t *testing.T, ch chan string, n int) []string {
	t.Helper()
	out := make([]string, 0, n)
	for len(out) < n {
		select {
		case v := <-ch:
			out = append(out, v)
		case <-time.After(2 * time.Second):
			t.Fatalf("等待回调超时，已收到 %v", out)
		}
	}
	return out
}

func assertNoEvent(t *testing.T, ch chan string) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("不应执行已回滚层回调: %s", v)
	case <-time.After(50 * time.Millisecond):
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

// v1.7.7 P1-02：嵌套事务 panic 被外层 recover 后，内层写入必须已回滚且回调丢弃。
func TestTxNestedPanicRollbackOnOuterRecover(t *testing.T) {
	ctx, db := txDB(t)
	events := make(chan string, 4)
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_t").Insert(ctx, map[string]any{"v": "outer"}); err != nil {
			return err
		}
		tx.OnCommit(func() { events <- "root" })
		func() {
			defer func() { _ = recover() }()
			_ = tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
				if _, err := inner.Table("tx_t").Insert(ctx, map[string]any{"v": "inner"}); err != nil {
					return err
				}
				inner.OnCommit(func() { events <- "inner" })
				panic("nested boom")
			})
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("外层 recover 后提交应成功: %v", err)
	}
	rows, err := db.Table("tx_t").Field("v").NoLimit().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["v"] != "outer" {
		t.Fatalf("内层 panic 应回滚，仅保留 outer 行: %v", rows)
	}
	if got := waitEvents(t, events, 1); got[0] != "root" {
		t.Fatalf("根回调应执行: %v", got)
	}
	assertNoEvent(t, events)
}
