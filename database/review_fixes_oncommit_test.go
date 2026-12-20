package database_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
)

// 回归 P-14：显式溢出 goroutine 上限耗尽后，溢出回调内联执行（不丢弃、可观测阻塞提交路径）。
func TestOnCommitOverflowLimitInlineWhenExhausted(t *testing.T) {
	ctx, db := txDBWithOptions(t,
		database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 1}),
		database.WithOnCommitOverflowLimit(1),
	)
	workerStarted := make(chan struct{})
	workerRelease := make(chan struct{})
	var once sync.Once
	// 占满唯一 worker
	if err := db.Transaction(ctx, func(_ context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			once.Do(func() { close(workerStarted) })
			<-workerRelease
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-workerStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("worker 回调未启动")
	}
	// 占满 Queue=1
	if err := db.Transaction(ctx, func(_ context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	overflowRelease := make(chan struct{})
	firstStarted := make(chan struct{})
	var overflowCalls sync.WaitGroup
	overflowCalls.Add(2)
	// 第一条溢出：上限 1，可启动 goroutine，提交应快速返回
	start := time.Now()
	if err := db.Transaction(ctx, func(_ context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			defer overflowCalls.Done()
			close(firstStarted)
			<-overflowRelease
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("未达上限的溢出应异步执行不阻塞提交: %v", elapsed)
	}
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("第一条溢出回调未启动")
	}

	// 第二条溢出：goroutine 已达上限 → 内联同步执行，提交被阻塞直到回调完成
	inlineDone := make(chan error, 1)
	go func() {
		inlineDone <- db.Transaction(ctx, func(_ context.Context, tx *database.Tx) error {
			tx.OnCommit(func() {
				defer overflowCalls.Done()
				<-overflowRelease
			})
			return nil
		})
	}()
	select {
	case err := <-inlineDone:
		t.Fatalf("超出上限的溢出回调应内联执行并阻塞提交路径（err=%v）", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(overflowRelease)
	select {
	case err := <-inlineDone:
		if err != nil {
			t.Fatalf("内联溢出提交失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("释放后内联溢出提交未返回")
	}
	close(workerRelease)
	wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatalf("WaitOnCommit 应等待内联/异步溢出回调全部完成: %v", err)
	}
	overflowCalls.Wait()
}
