//go:build integration

package redisbackend_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/queue/driver/redisbackend"
	goredis "github.com/redis/go-redis/v9"
)

// newIntegrationBackend 连接真实 Redis（RISEGO_TEST_REDIS_ADDR，如 127.0.0.1:6379），
// 未配置时跳过；每个测试使用随机前缀并在 Cleanup 中按前缀 SCAN 清理键，不执行 FLUSHDB。
func newIntegrationBackend(t *testing.T) (*redisbackend.RedisBackend, *goredis.Client, string) {
	t.Helper()
	addr := os.Getenv("RISEGO_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未设置 RISEGO_TEST_REDIS_ADDR，跳过真实 Redis 集成测试")
	}
	ctx := context.Background()
	client := goredis.NewClient(&goredis.Options{Addr: addr})
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("已设置 RISEGO_TEST_REDIS_ADDR 但真实 Redis 不可用: %v", err)
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	prefix := fmt.Sprintf("rise:it:%s:", hex.EncodeToString(b[:]))
	backend := redisbackend.New(client, redisbackend.WithPrefix(prefix))
	t.Cleanup(func() {
		cleanupPrefix(ctx, client, prefix+"*")
		_ = client.Close()
	})
	return backend, client, prefix
}

func cleanupPrefix(ctx context.Context, client *goredis.Client, pattern string) {
	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return
		}
		if len(keys) > 0 {
			_ = client.Del(ctx, keys...).Err()
		}
		if next == 0 {
			return
		}
		cursor = next
	}
}

// F-02：真实 Redis 下两个独立 backend 实例共享前缀并发投递，ID 全局唯一不丢任务。
func TestRedisIntegrationMultiInstanceEnqueueIDs(t *testing.T) {
	ctx := context.Background()
	b1, client, prefix := newIntegrationBackend(t)
	b2 := redisbackend.New(client, redisbackend.WithPrefix(prefix))
	const perInstance = 40
	var wg sync.WaitGroup
	errCh := make(chan error, perInstance*2)
	for _, b := range []*redisbackend.RedisBackend{b1, b2} {
		for i := 0; i < perInstance; i++ {
			wg.Add(1)
			go func(b *redisbackend.RedisBackend, i int) {
				defer wg.Done()
				errCh <- b.Enqueue(ctx, queue.EnqueueSpec{
					Name: "multi", Payload: []byte(fmt.Sprintf("p-%d", i)), MaxAttempts: 1,
				})
			}(b, i)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("并发 Enqueue 失败: %v", err)
		}
	}
	got := map[string]bool{}
	for i := 0; i < perInstance*2; i++ {
		c, err := b1.Claim(ctx, time.Minute)
		if err != nil || c == nil {
			t.Fatalf("Claim #%d: %v %+v", i, err, c)
		}
		if got[c.ID] {
			t.Fatalf("出现重复任务 ID=%s", c.ID)
		}
		got[c.ID] = true
	}
	if n := len(got); n != perInstance*2 {
		t.Fatalf("应认领 %d 条，实际 %d", perInstance*2, n)
	}
	if c, _ := b1.Claim(ctx, time.Minute); c != nil {
		t.Fatalf("不应有多余任务: %+v", c)
	}
}

// 真实 Redis 全链路：unique/Claim/Renew/Complete/Fail 归档/RetryFailed。
func TestRedisIntegrationLifecycle(t *testing.T) {
	ctx := context.Background()
	b, _, prefix := newIntegrationBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{
		Name: "mail", Payload: []byte(`{"to":"a"}`), MaxAttempts: 2, Priority: 1, UniqueKey: "u1",
	}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	// unique 冲突静默
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte(`{"to":"b"}`), MaxAttempts: 2, UniqueKey: "u1"}); err != nil {
		t.Fatalf("Enqueue 冲突: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.ClaimToken == "" {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	if c.Name != "mail" || string(c.Payload) != `{"to":"a"}` || c.MaxAttempts != 2 {
		t.Fatalf("任务内容不符: %+v", c)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if err := b.CompleteClaimed(ctx, *c); err != nil {
		t.Fatalf("CompleteClaimed: %v", err)
	}
	if err := b.CompleteClaimed(ctx, *c); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("重复 CompleteClaimed 应 conflict: %v", err)
	}
	// unique 释放后同 key 可再次投递
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail2", Payload: []byte("2"), MaxAttempts: 1, UniqueKey: "u1"}); err != nil {
		t.Fatalf("unique 释放后 Enqueue: %v", err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("Claim#2: %v %+v", err, c2)
	}
	// Fail 达到上限 → 归档 → RetryFailed → 重新认领
	if err := b.FailClaimed(ctx, *c2, 1, time.Now(), "boom"); err != nil {
		t.Fatalf("FailClaimed archive: %v", err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil || len(failed) != 1 || failed[0].Error != "boom" || string(failed[0].Payload) != "2" {
		t.Fatalf("Failed: %v %+v", err, failed)
	}
	n, err := b.RetryFailed(ctx, []string{c2.ID})
	if err != nil || n != 1 {
		t.Fatalf("RetryFailed=%d,%v", n, err)
	}
	c3, err := b.Claim(ctx, time.Minute)
	if err != nil || c3 == nil || c3.ID != c2.ID || c3.Attempts != 0 {
		t.Fatalf("重投后 Claim: %v %+v", err, c3)
	}
	if err := b.CompleteClaimed(ctx, *c3); err != nil {
		t.Fatalf("清理任务: %v", err)
	}
	_ = prefix
}

// 真实 Redis Fencing + 租约过期 attempts 归档。
func TestRedisIntegrationFencedAndExpiry(t *testing.T) {
	ctx := context.Background()
	b, client, prefix := newIntegrationBackend(t)
	expire := func(id string) {
		t.Helper()
		if err := client.ZAdd(ctx, prefix+"running", goredis.Z{
			Score: float64(time.Now().Add(-time.Minute).Unix()), Member: id,
		}).Err(); err != nil {
			t.Fatalf("expire running: %v", err)
		}
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "job", Payload: []byte("p"), MaxAttempts: 2}); err != nil {
		t.Fatal(err)
	}
	c1, err := b.Claim(ctx, time.Minute)
	if err != nil || c1 == nil {
		t.Fatalf("Claim#1: %v %+v", err, c1)
	}
	expire(c1.ID)
	if n, err := b.RequeueExpired(ctx); err != nil || n != 1 {
		t.Fatalf("RequeueExpired=%d,%v", n, err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil || c2.Attempts != 1 {
		t.Fatalf("Claim#2: %v %+v", err, c2)
	}
	// 旧 token 的 Complete/Fail/Renew 均须拒绝
	if err := b.CompleteClaimed(ctx, *c1); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 Complete 应 conflict: %v", err)
	}
	if err := b.FailClaimed(ctx, *c1, 1, time.Now(), "old"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 Fail 应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, *c1, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 Renew 应 conflict: %v", err)
	}
	// 新 token 续期成功
	if err := b.RenewLease(ctx, *c2, time.Minute); err != nil {
		t.Fatalf("新 Renew 应成功: %v", err)
	}
	// 再次过期 → 达到 MaxAttempts=2 归档
	expire(c2.ID)
	if n, err := b.RequeueExpired(ctx); err != nil || n != 0 {
		t.Fatalf("RequeueExpired#2=%d,%v want 0", n, err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil || len(failed) != 1 || string(failed[0].Payload) != "p" || failed[0].MaxAttempts != 2 {
		t.Fatalf("归档不符: %v %+v", err, failed)
	}
}

// 真实 Redis 并发 Claim/Complete 不丢不重。
func TestRedisIntegrationConcurrentClaimNoLoss(t *testing.T) {
	ctx := context.Background()
	b, client, prefix := newIntegrationBackend(t)
	const total = 100
	for i := 0; i < total; i++ {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "n", Payload: []byte(fmt.Sprint(i)), MaxAttempts: 5}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				c, err := b.Claim(ctx, time.Minute)
				if err != nil {
					t.Errorf("Claim: %v", err)
					return
				}
				if c == nil {
					return
				}
				mu.Lock()
				seen[c.ID]++
				mu.Unlock()
				if err := b.CompleteClaimed(ctx, *c); err != nil {
					t.Errorf("Complete: %v", err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(seen) != total {
		t.Fatalf("领取任务数=%d, want %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("任务 %s 被认领 %d 次", id, n)
		}
	}
	if n, _ := client.ZCard(ctx, prefix+"ready").Result(); n != 0 {
		t.Fatalf("ready 残留 %d", n)
	}
	if n, _ := client.ZCard(ctx, prefix+"running").Result(); n != 0 {
		t.Fatalf("running 残留 %d", n)
	}
	if n, _ := client.HLen(ctx, prefix+"data").Result(); n != 0 {
		t.Fatalf("data 残留 %d", n)
	}
}

// 真实 Redis 并发 Fail 归档与 RetryFailed 重建失败列表：新归档记录不得丢失。
func TestRedisIntegrationConcurrentFailAndRetryFailed(t *testing.T) {
	ctx := context.Background()
	b, _, _ := newIntegrationBackend(t)
	const oldN, newN = 10, 20
	var oldIDs []string
	for i := 0; i < oldN; i++ {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "old", Payload: []byte("o"), MaxAttempts: 1}); err != nil {
			t.Fatal(err)
		}
		c, err := b.Claim(ctx, time.Minute)
		if err != nil || c == nil {
			t.Fatalf("old Claim: %v %v", err, c)
		}
		if err := b.FailClaimed(ctx, *c, 1, time.Now(), "old-err"); err != nil {
			t.Fatalf("old Fail: %v", err)
		}
		oldIDs = append(oldIDs, c.ID)
	}
	for i := 0; i < newN; i++ {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "new", Payload: []byte("n"), MaxAttempts: 1}); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	var retried int64
	var retryErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		retried, retryErr = b.RetryFailed(ctx, oldIDs)
	}()

	var archivedNew, completedOld int
	var procErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		deadline := time.Now().Add(10 * time.Second)
		for archivedNew < newN && time.Now().Before(deadline) {
			c, err := b.Claim(ctx, time.Minute)
			if err != nil {
				procErr = err
				return
			}
			if c == nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			if c.Name == "new" {
				if err := b.FailClaimed(ctx, *c, 1, time.Now(), "new-err"); err != nil {
					procErr = err
					return
				}
				archivedNew++
			} else {
				if err := b.CompleteClaimed(ctx, *c); err != nil {
					procErr = err
					return
				}
				completedOld++
			}
		}
	}()
	close(start)
	wg.Wait()
	if retryErr != nil || retried != oldN {
		t.Fatalf("RetryFailed=%d,%v want %d,nil", retried, retryErr, oldN)
	}
	if procErr != nil {
		t.Fatalf("并发处理失败: %v", procErr)
	}
	if archivedNew != newN {
		t.Fatalf("新归档任务数=%d, want %d", archivedNew, newN)
	}
	failed, err := b.Failed(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	newCount, oldCount := 0, 0
	for _, fj := range failed {
		switch fj.Name {
		case "new":
			newCount++
		case "old":
			oldCount++
		}
	}
	if newCount != newN {
		t.Fatalf("并发 RetryFailed 后新失败记录丢失: got %d, want %d (old=%d)", newCount, newN, oldCount)
	}
	if oldCount != 0 {
		t.Fatalf("旧失败任务应全部重投，不应残留失败列表: oldCount=%d", oldCount)
	}
}
