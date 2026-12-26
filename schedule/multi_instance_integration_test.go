//go:build integration

package schedule

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	cachedb "github.com/baibanser/risego/v2/cache/database"
	cacheredis "github.com/baibanser/risego/v2/cache/redis"
	"github.com/baibanser/risego/v2/database"
	goredis "github.com/redis/go-redis/v9"
)

type scheduleSharedStore interface {
	cache.Store
	cache.LockStore
}

// 多实例/重启语义：同一固定时钟槽位下，两个 Runner 共享锁与槽位存储只执行一次，
// 并发竞态触发也只执行一次。真实 PostgreSQL c计时 与真实 Redis 驱动均验证。
func runSharedStoreDedupe(t *testing.T, store scheduleSharedStore, prefix string) {
	t.Helper()
	fixed := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	newRunner := func(taskName string, runs *atomic.Int32) *Runner {
		r := New().WithTickInterval(2 * time.Millisecond).
			WithLocker(store).WithLockTTL(2 * time.Second).WithLastRunStore(store)
		stateOf(r).setNow(func() time.Time { return fixed })
		if err := r.Add(Task{Name: taskName, Interval: time.Hour, Fn: func(ctx context.Context) error {
			runs.Add(1)
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 顺序两实例（模拟重启/互斥释放后另一实例进入同一槽位）
	seqName := fmt.Sprintf("%s-seq-%d", prefix, time.Now().UnixNano())
	var seqRuns atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := newRunner(seqName, &seqRuns).RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce 1: %v", err)
	}
	if err := newRunner(seqName, &seqRuns).RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce 2: %v", err)
	}
	if got := seqRuns.Load(); got != 1 {
		t.Fatalf("共享 %s 槽位去重失败：执行 %d 次，期望 1", prefix, got)
	}

	// 并发两实例同时抢同一槽位（锁 + 槽位存储）
	parName := fmt.Sprintf("%s-par-%d", prefix, time.Now().UnixNano())
	var parRuns atomic.Int32
	var wg sync.WaitGroup
	errsCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		r := newRunner(parName, &parRuns)
		wg.Add(1)
		go func() { defer wg.Done(); errsCh <- r.RunOnce(ctx) }()
	}
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		if err != nil {
			t.Fatalf("并发 RunOnce: %v", err)
		}
	}
	if got := parRuns.Load(); got != 1 {
		t.Fatalf("并发共享 %s 槽位应只执行 1 次，实际 %d", prefix, got)
	}
}

func TestScheduleMultiInstancePostgres(t *testing.T) {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("未设置 RISEGO_TEST_PG_DSN，跳过 PG 调度集成测试")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Skipf("PG 不可用: %v", err)
	}
	defer pool.Close()
	store := cachedb.New(database.New(pool))
	if err := store.Ensure(ctx); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	runSharedStoreDedupe(t, store, "pg")
}

func TestScheduleMultiInstanceRedis(t *testing.T) {
	addr := os.Getenv("RISEGO_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未设置 RISEGO_TEST_REDIS_ADDR，跳过 Redis 调度集成测试")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("已设置 RISEGO_TEST_REDIS_ADDR 但 Redis 不可用: %v", err)
	}
	runSharedStoreDedupe(t, cacheredis.New(client), "redis")
}
