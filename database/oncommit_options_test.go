package database_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestOnCommitSyncOverflowAndFailureHandler(t *testing.T) {
	failures := make(chan database.OnCommitFailure, 4)
	ctx, db := txDBWithOptions(t,
		database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 1}),
		database.WithOnCommitOverflow(database.OnCommitOverflowSync),
		database.WithOnCommitFailureHandler(func(f database.OnCommitFailure) { failures <- f }),
	)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			once.Do(func() { close(started) })
			<-release
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-started
	// 占满 Queue。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 队列满：Sync 模式在 Transaction 返回前内联执行；失败也进入观察器。
	var ran atomic.Bool
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommitError(func() error {
			ran.Store(true)
			return errs.NewError("conflict", "overflow failure")
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !ran.Load() {
		t.Fatal("Sync 溢出模式回调应在 Transaction 返回前执行")
	}
	select {
	case f := <-failures:
		if !f.Overflow || f.Err == nil || f.Panic != nil {
			t.Fatalf("观察器应收到溢出回调错误: %+v", f)
		}
	default:
		t.Fatal("失败观察器未被调用")
	}
	close(release)
	wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatalf("WaitOnCommit: %v", err)
	}
}

func TestOnCommitFailureHandlerWithErrorAndPanic(t *testing.T) {
	failures := make(chan database.OnCommitFailure, 6)
	ctx, db := txDBWithOptions(t,
		database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 8}),
		database.WithOnCommitFailureHandler(func(f database.OnCommitFailure) { failures <- f }),
	)
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommitError(func() error { return errs.NewError("conflict", "callback error") })
		tx.OnCommit(func() {}) // 成功回调不触发观察器
		tx.OnCommitError(func() error { return errors.New("plain error") })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommitError(func() error { panic("callback panic") })
		tx.OnCommit(func() { panic("plain panic") })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatalf("WaitOnCommit: %v", err)
	}
	close(failures)
	var gotErr, gotPanic int
	for f := range failures {
		if f.Err != nil {
			gotErr++
		}
		if f.Panic != nil {
			gotPanic++
		}
	}
	if gotErr != 2 || gotPanic != 2 {
		t.Fatalf("失败观察器统计错误 err=%d panic=%d", gotErr, gotPanic)
	}
}
