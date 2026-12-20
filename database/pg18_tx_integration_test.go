//go:build integration

package database_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
)

// RG20-034：PostgreSQL 18 上验证小连接池并发事务、嵌套 SAVEPOINT、回滚、取消、
// 唯一约束错误映射与连接复用（-race 下验证无数据竞争/连接泄漏）。
func TestPG18TransactionConcurrencyPoolCancelAndErrorMapping(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{
		DSN:      testpg.DSN(t),
		MaxConns: 4,
		MinConns: 1,
	})
	if err != nil {
		t.Fatalf("打开隔离连接池失败: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(db.Close)
	t.Logf("PostgreSQL server_version=%s", pg18ServerVersion(ctx, db))

	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "pg18_tx_item"`,
		`CREATE TABLE "pg18_tx_item" (
  id BIGSERIAL PRIMARY KEY,
  worker INTEGER NOT NULL,
  val INTEGER NOT NULL CHECK (val > 0),
  UNIQUE (worker, val)
)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("DDL 失败: %v\n%s", err, ddl)
		}
	}

	// 嵌套 SAVEPOINT：内层失败被外层捕获 → 仅内层回滚，外层写入提交。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 1}); err != nil {
			return err
		}
		innerErr := tx.Transaction(ctx, func(ctx context.Context, inner *database.Tx) error {
			if _, err := inner.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 2}); err != nil {
				return err
			}
			return errs.NewError("conflict", "内层回滚")
		})
		if innerErr == nil {
			return errors.New("内层事务应返回错误")
		}
		return nil
	}); err != nil {
		t.Fatalf("捕获内层错误后外层应提交: %v", err)
	}
	// 根事务回滚：写入不保留。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 3}); err != nil {
			return err
		}
		return errs.NewError("conflict", "根回滚")
	}); err == nil {
		t.Fatal("根事务应返回回滚错误")
	}
	type countRow struct {
		N int64 `db:"n"`
	}
	count := func(where string, args ...any) int64 {
		t.Helper()
		q := `SELECT count(*) AS n FROM "pg18_tx_item"`
		if where != "" {
			q += " WHERE " + where
		}
		got, err := database.QueryAs[countRow](ctx, db, q, args...)
		if err != nil || len(got) != 1 {
			t.Fatalf("count 查询失败: %v %+v", err, got)
		}
		return got[0].N
	}
	if n := count(`worker = 0 AND val = 1`); n != 1 {
		t.Fatalf("外层提交行缺失: %d", n)
	}
	if n := count(`worker = 0 AND val IN (2, 3)`); n != 0 {
		t.Fatalf("内层/根回滚写入不应存在: %d", n)
	}

	// 唯一约束错误映射（ERROR 23505 → db.unique_violation）且事务连接可复用。
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, ierr := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 1})
		return ierr
	})
	if !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("重复唯一键应映射 db.unique_violation: %v", err)
	}
	// CHECK 约束拒绝必须返回错误而不污染连接。
	if _, err := db.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": -1}); err == nil {
		t.Fatal("CHECK 约束应拒绝非法值")
	}

	// 取消上下文：事务中取消后继续写必须失败（保留 context.Canceled 语义），并回滚。
	cctx, cancel := context.WithCancel(ctx)
	err = db.Transaction(cctx, func(ctx context.Context, tx *database.Tx) error {
		if _, ierr := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 4}); ierr != nil {
			return ierr
		}
		cancel()
		_, ierr := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 0, "val": 5})
		return ierr
	})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后写事务应返回 context.Canceled: %v", err)
	}
	if n := count(`worker = 0 AND val IN (4, 5)`); n != 0 {
		t.Fatalf("取消事务写入不应保留: %d", n)
	}

	// 小连接池（MaxConns=4）并发事务：8 goroutine × 3 轮，2 轮提交 + 1 轮回滚。
	const workers, rounds = 8, 3
	var wg sync.WaitGroup
	errCh := make(chan error, workers*rounds)
	for w := 1; w <= workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				commit := round < 2
				val := round + 1
				if !commit {
					val = 999
				}
				terr := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
					if _, ierr := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": worker, "val": val}); ierr != nil {
						return ierr
					}
					// 事务内可见性检查（同时验证连接绑定与作用域）。
					rows, ierr := tx.Table("pg18_tx_item").Where("worker", worker).Where("val", val).Field("val").NoLimit().Get(ctx)
					if ierr != nil {
						return ierr
					}
					if len(rows) != 1 {
						return errors.New("事务内插入行不可见")
					}
					if !commit {
						return errs.NewError("conflict", "主动回滚")
					}
					return nil
				})
				if commit && terr != nil {
					errCh <- terr
					return
				}
				if !commit && terr == nil {
					errCh <- errors.New("回滚轮不应提交成功")
					return
				}
				// 回滚轮预期错误为业务 conflict（或唯一冲突若重复执行），不向上传播。
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("并发事务出现非预期错误: %v", e)
	}
	if n := count(`worker > 0 AND val <> 999`); n != workers*2 {
		t.Fatalf("并发提交行数=%d want=%d", n, workers*2)
	}
	if n := count(`val = 999`); n != 0 {
		t.Fatalf("并发回滚轮不应留下行: %d", n)
	}

	// 并发结束后连接池可用且无泄漏：剩余连接上继续执行事务成功。
	tctx, tcancel := context.WithTimeout(ctx, 3*time.Second)
	defer tcancel()
	if err := db.Transaction(tctx, func(ctx context.Context, tx *database.Tx) error {
		_, ierr := tx.Table("pg18_tx_item").Insert(ctx, map[string]any{"worker": 99, "val": 1})
		return ierr
	}); err != nil {
		t.Fatalf("并发结束后连接池应可复用: %v", err)
	}
	if n := count(`worker = 99 AND val = 1`); n != 1 {
		t.Fatalf("并发后事务写入缺失: %d", n)
	}
}
