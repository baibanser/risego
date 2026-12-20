package database_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
)

// v1.7.0（ADR-025）：OnCommit 有界执行器：队列满降级独立 goroutine（不丢弃、不阻塞提交），WaitOnCommit 排空。
func TestOnCommitBoundedExecutorAndWait(t *testing.T) {
	ctx, db := txDBWithOptions(t, database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 1}))
	var ran1, ran2, ran3 atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			once.Do(func() { close(started) })
			<-release
			ran1.Add(1)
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
	// 第二条进入队列（Queue=1）
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { ran2.Add(1) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 第三条队列已满：提交路径不应阻塞
	start := time.Now()
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { ran3.Add(1) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("队列满时提交路径不应阻塞: %v", elapsed)
	}
	// WaitOnCommit 尊重 ctx 超时
	wctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	if err := db.WaitOnCommit(wctx); err == nil {
		t.Fatal("回调未完成时 WaitOnCommit 应超时")
	}
	cancel()
	close(release)
	wctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if err := db.WaitOnCommit(wctx2); err != nil {
		t.Fatalf("释放后 WaitOnCommit 应排空: %v", err)
	}
	var count2, count3 int32
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() { atomic.AddInt32(&count2, 1) })
		tx.OnCommit(func() { atomic.AddInt32(&count3, 1) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wctx3, cancel3 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel3()
	if err := db.WaitOnCommit(wctx3); err != nil {
		t.Fatalf("WaitOnCommit 失败: %v", err)
	}
	if count2 != 1 || count3 != 1 {
		t.Fatalf("批量回调应全部执行: %d %d", count2, count3)
	}
	// 未启用有界执行器时 WaitOnCommit 立即返回
	plainCtx, plainDB := txDBWithOptions(t)
	if err := plainDB.WaitOnCommit(plainCtx); err != nil {
		t.Fatalf("默认模式 WaitOnCommit 应为 nil: %v", err)
	}
}

// v1.7.9：未显式配置时默认启用有界 OnCommit 执行器，WaitOnCommit 可等待默认执行器排空。
func TestDefaultOnCommitExecutorWaits(t *testing.T) {
	ctx, db := txDBWithOptions(t)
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
	wctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	if err := db.WaitOnCommit(wctx); err == nil {
		t.Fatal("默认执行器有待处理回调时 WaitOnCommit 应等待超时")
	}
	cancel()
	close(release)
	wctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if err := db.WaitOnCommit(wctx2); err != nil {
		t.Fatalf("默认执行器排空失败: %v", err)
	}
}

// v1.7.1（ADR-026）：DB.Close 关闭连接池前等待有界 OnCommit 回调排空（5s 宽限）。
func TestDBCloseWaitsOnCommit(t *testing.T) {
	ctx, db := txDBWithOptions(t, database.WithOnCommitConfig(database.OnCommitConfig{Workers: 1, Queue: 1}))
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		tx.OnCommit(func() {
			close(started)
			<-release
			close(done)
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-started
	closed := make(chan struct{})
	go func() { db.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("回调未完成前 DB.Close 不应返回")
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("回调释放后 DB.Close 应及时返回")
	}
	select {
	case <-done:
	default:
		t.Fatal("回调应已完成")
	}
}
