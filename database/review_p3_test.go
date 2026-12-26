package database_test

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
)

func TestReviewPageOverflowRejected(t *testing.T) {
	if _, _, err := database.NewQueryBuilder("t").Page(math.MaxInt, 10).SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("QueryBuilder.Page 溢出应 invalid_argument: %v", err)
	}
	a := database.NewQueryBuilder("t").Limit(1)
	b := database.NewQueryBuilder("t").Limit(1)
	if _, _, err := a.Union(b).Page(math.MaxInt, 10).SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("CompoundQuery.Page 溢出应 invalid_argument: %v", err)
	}
}

func TestReviewOnCommitWorkersExitAfterClose(t *testing.T) {
	ctx := context.Background()
	dsn := testpg.DSN(t)
	open := func() *database.DB {
		pool, err := database.Open(ctx, database.Options{DSN: dsn})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		return database.New(pool, database.WithOnCommitConfig(database.OnCommitConfig{Workers: 2, Queue: 8}))
	}
	// 预热
	for i := 0; i < 2; i++ {
		db := open()
		_ = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			tx.OnCommit(func() {})
			return nil
		})
		db.Close()
	}
	time.Sleep(50 * time.Millisecond)
	before := runtime.NumGoroutine()
	var ran int32
	for i := 0; i < 20; i++ {
		db := open()
		if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
			tx.OnCommit(func() { atomic.AddInt32(&ran, 1) })
			return nil
		}); err != nil {
			t.Fatalf("Transaction: %v", err)
		}
		db.Close()
	}
	if ran != 20 {
		t.Fatalf("OnCommit 回调执行次数=%d，期望 20", ran)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		if runtime.NumGoroutine() <= before+10 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("DB.Close 后 OnCommit worker 未退出: before=%d after=%d delta=%d",
				before, runtime.NumGoroutine(), runtime.NumGoroutine()-before)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
