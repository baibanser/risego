package database_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
)

// R-07：有界队列满时 OnCommit 回调降级为独立 goroutine 执行（不丢弃、不阻塞提交），
// WaitOnCommit 仍等待降级回调完成。
func TestOnCommitQueueFullFallsBackWithoutDrop(t *testing.T) {
	ctx, db := txDBWithOptions(t, database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 1}))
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
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("首个回调应开始执行")
	}
	// 第二条占满 Queue=1。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 第三条队列已满：降级执行，提交不阻塞。
	var overflowRan atomic.Bool
	start := time.Now()
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { overflowRan.Store(true) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("队列满时提交路径不应阻塞: %v", elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !overflowRan.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !overflowRan.Load() {
		t.Fatal("队列满时回调不应被丢弃")
	}
	close(release)
	wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.WaitOnCommit(wctx); err != nil {
		t.Fatalf("WaitOnCommit 应等待降级回调完成: %v", err)
	}
}
