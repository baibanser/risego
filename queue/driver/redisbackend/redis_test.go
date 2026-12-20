package redisbackend_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/queue/driver/redisbackend"
	goredis "github.com/redis/go-redis/v9"
)

// newTestBackend 复用 cache/redis 测试的 miniredis 模式（无需外部 Redis）。
func newTestBackend(t *testing.T) (*redisbackend.RedisBackend, *goredis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return redisbackend.New(client), client
}

func zcard(t *testing.T, client *goredis.Client, key string) int64 {
	t.Helper()
	n, err := client.ZCard(context.Background(), key).Result()
	if err != nil {
		t.Fatalf("ZCard %s: %v", key, err)
	}
	return n
}

// TestEnqueueClaimRoundTrip 投递→认领往返，元数据完整透传。
func TestEnqueueClaimRoundTrip(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{
		Name: "mail", Payload: []byte(`{"to":"a"}`), MaxAttempts: 3, Priority: 1,
	}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if c == nil {
		t.Fatal("期望认领到任务，实际为 nil")
	}
	if c.Name != "mail" || string(c.Payload) != `{"to":"a"}` {
		t.Fatalf("任务内容不符: %+v", c)
	}
	if c.Attempts != 0 || c.MaxAttempts != 3 {
		t.Fatalf("attempts/max 不符: got %d/%d want 0/3", c.Attempts, c.MaxAttempts)
	}
	// 认领后队列清空
	if n := zcard(t, client, "rise:jobs:ready"); n != 0 {
		t.Fatalf("ready 残留 %d 条", n)
	}
}

// TestTraceIDRoundTrip v1.4.1：WithTraceID 经 data hash id:trace 落库，
// Claim 回填 TraceID（对齐 PG 后端）；Complete 清理 trace 字段防泄漏。
func TestTraceIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{
		Name: "mail", Payload: []byte("{}"), MaxAttempts: 1, TraceID: "tid-abc",
	}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %v", c, err)
	}
	if c.TraceID != "tid-abc" {
		t.Fatalf("TraceID=%q, want tid-abc", c.TraceID)
	}
	if err := b.Complete(ctx, c.ID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	// data hash 应完全清空（含 id:trace 辅助字段）
	if n, err := client.HLen(ctx, "rise:jobs:data").Result(); err != nil || n != 0 {
		t.Fatalf("Complete 后 data 残留 %d 字段（err=%v）", n, err)
	}
}

// TestTraceIDEmpty 未携带 trace 的任务 Claim 回填空串（与 PG NULL→空串一致）。
func TestTraceIDEmpty(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte("{}"), MaxAttempts: 1}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %v", c, err)
	}
	if c.TraceID != "" {
		t.Fatalf("未带 trace 应回填空串，实际 %q", c.TraceID)
	}
}

// TestUniqueConflictDONothing unique 冲突时第二次投递 DO NOTHING。
func TestUniqueConflictDONothing(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("1"), UniqueKey: "k1"}); err != nil {
		t.Fatalf("Enqueue#1: %v", err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("2"), UniqueKey: "k1"}); err != nil {
		t.Fatalf("Enqueue#2: %v", err)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != 1 {
		t.Fatalf("unique 冲突未拦截：ready 有 %d 条（v1.3.3 前管道误用导致带 UniqueKey 的投递全被丢弃）", n)
	}
}

// TestFailRequeuePersistsAttempts 核心回归：attempts 持久化，耗尽后必须归档。
func TestFailRequeuePersistsAttempts(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	past := time.Now().Add(-time.Second)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "boom", Payload: []byte("x"), MaxAttempts: 3}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		c, err := b.Claim(ctx, time.Minute)
		if err != nil || c == nil {
			t.Fatalf("第 %d 次 Claim: %v (job=%v)", attempt, err, c)
		}
		if c.Attempts != attempt {
			t.Fatalf("第 %d 次 Claim attempts=%d, want %d（attempts 未持久化会无限重试）", attempt, c.Attempts, attempt)
		}
		if err := b.Fail(ctx, *c, c.Attempts+1, past, "boom"); err != nil {
			t.Fatalf("第 %d 次 Fail: %v", attempt, err)
		}
	}
	// nextAttempt=3 >= MaxAttempts=3 → 归档
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("第 3 次 Claim: %v (job=%v)", err, c)
	}
	if err := b.Fail(ctx, *c, 3, past, "final error"); err != nil {
		t.Fatalf("归档 Fail: %v", err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil {
		t.Fatalf("Failed: %v", err)
	}
	if len(failed) != 1 || failed[0].Name != "boom" || failed[0].Error != "final error" {
		t.Fatalf("归档内容不符: %+v", failed)
	}
	if failed[0].MaxAttempts != 3 {
		t.Fatalf("FailedJob.MaxAttempts=%d, want 3", failed[0].MaxAttempts)
	}
	// 归档后不再重投
	if c, err := b.Claim(ctx, time.Minute); err != nil || c != nil {
		t.Fatalf("归档后仍可认领: %v (job=%v)", err, c)
	}
	// data hash 已清理
	if n, err := client.HLen(ctx, "rise:jobs:data").Result(); err != nil || n != 0 {
		t.Fatalf("data hash 残留 %d 项 (err=%v)", n, err)
	}
}

// TestCompleteReleasesUnique Complete 后释放 unique 键，同键可再次投递。
func TestCompleteReleasesUnique(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("1"), UniqueKey: "u1"}); err != nil {
		t.Fatalf("Enqueue#1: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v (job=%v)", err, c)
	}
	if err := b.Complete(ctx, c.ID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	// unique 释放 → 同键可再次投递
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("2"), UniqueKey: "u1"}); err != nil {
		t.Fatalf("Enqueue#2（unique 未释放）: %v", err)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != 1 {
		t.Fatalf("Complete 后再投递，ready=%d, want 1", n)
	}
}

// TestFailRequeueKeepsUnique 重排（仍 pending）期间 unique 键必须保留。
func TestFailRequeueKeepsUnique(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("1"), UniqueKey: "u2", MaxAttempts: 5}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v (job=%v)", err, c)
	}
	if err := b.Fail(ctx, *c, 1, time.Now().Add(-time.Second), "retry me"); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	// 重排期间同键投递应被拦截
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("2"), UniqueKey: "u2"}); err != nil {
		t.Fatalf("Enqueue#2: %v", err)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != 0 {
		t.Fatalf("重排期间 unique 被提前释放，ready=%d", n)
	}
	if n := zcard(t, client, "rise:jobs:delayed"); n != 1 {
		t.Fatalf("delayed=%d, want 1", n)
	}
}

// TestRequeueExpired 租约过期重投并返回真实数量。
func TestRequeueExpired(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "stuck", Payload: []byte("x"), MaxAttempts: 3}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v (job=%v)", err, c)
	}
	// 伪造租约过期：running score 改为过去
	if err := client.ZAdd(ctx, "rise:jobs:running", goredis.Z{
		Score: float64(time.Now().Add(-time.Minute).Unix()), Member: c.ID,
	}).Err(); err != nil {
		t.Fatalf("伪造过期: %v", err)
	}
	n, err := b.RequeueExpired(ctx)
	if err != nil {
		t.Fatalf("RequeueExpired: %v", err)
	}
	if n != 1 {
		t.Fatalf("RequeueExpired=%d, want 1（v1.3.3 前恒返 0）", n)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("重投后 Claim: %v (job=%v)", err, c2)
	}
	if c2.ID != c.ID {
		t.Fatalf("重投任务 ID 不符: got %s want %s", c2.ID, c.ID)
	}
}

// TestRetryFailedPreservesMetadata RetryFailed 还原 attempts=0 且保留 max/priority。
func TestRetryFailedPreservesMetadata(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	past := time.Now().Add(-time.Second)

	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "heavy", Payload: []byte("x"), MaxAttempts: 7, Priority: 4, TraceID: "trace-heavy"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v (job=%v)", err, c)
	}
	if err := b.Fail(ctx, *c, 7, past, "dead"); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	n, err := b.RetryFailed(ctx, []string{c.ID})
	if err != nil {
		t.Fatalf("RetryFailed: %v", err)
	}
	if n != 1 {
		t.Fatalf("RetryFailed=%d, want 1", n)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("重投后 Claim: %v (job=%v)", err, c2)
	}
	if c2.ID != c.ID {
		t.Fatalf("ID 不符: %s", c2.ID)
	}
	if c2.Attempts != 0 {
		t.Fatalf("重投 attempts=%d, want 0", c2.Attempts)
	}
	if c2.MaxAttempts != 7 {
		t.Fatalf("重投 max=%d, want 7（v1.3.3 前硬编码 5）", c2.MaxAttempts)
	}
	if c2.TraceID != "trace-heavy" {
		t.Fatalf("重投 trace=%q, want trace-heavy", c2.TraceID)
	}
}

// TestDelayedPromotionPreservesPriority delayed 到期提升后仍按优先级排序。
func TestDelayedPromotionPreservesPriority(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	// 先入 delayed（RunAt 未来），再人为把 score 改为过去触发 promote
	low, high := queue.EnqueueSpec{Name: "low", Payload: []byte("1"), Priority: 1, RunAt: time.Now().Add(2 * time.Second)},
		queue.EnqueueSpec{Name: "high", Payload: []byte("9"), Priority: 9, RunAt: time.Now().Add(2 * time.Second)}
	if err := b.Enqueue(ctx, low); err != nil {
		t.Fatalf("Enqueue low: %v", err)
	}
	if err := b.Enqueue(ctx, high); err != nil {
		t.Fatalf("Enqueue high: %v", err)
	}
	past := float64(time.Now().Add(-time.Second).Unix())
	for _, id := range []string{"1", "2"} {
		if err := client.ZAdd(ctx, "rise:jobs:delayed", goredis.Z{Score: past, Member: id}).Err(); err != nil {
			t.Fatalf("伪造到期: %v", err)
		}
	}
	// high（id=2, prio=9）应先出
	first, err := b.Claim(ctx, time.Minute)
	if err != nil || first == nil {
		t.Fatalf("Claim#1: %v (job=%v)", err, first)
	}
	if first.Name != "high" {
		t.Fatalf("promote 丢优先级：先出的是 %s, want high", first.Name)
	}
	second, err := b.Claim(ctx, time.Minute)
	if err != nil || second == nil {
		t.Fatalf("Claim#2: %v (job=%v)", err, second)
	}
	if second.Name != "low" {
		t.Fatalf("次序不符: got %s, want low", second.Name)
	}
}

// TestClaimLegacyFormat 兼容旧格式（attempts/max 内嵌 JSON、无辅助字段）。
func TestClaimLegacyFormat(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)

	if err := client.HSet(ctx, "rise:jobs:data", "5",
		`{"name":"legacy","payload":"x","attempts":2,"max":4}`).Err(); err != nil {
		t.Fatalf("HSet 旧格式: %v", err)
	}
	if err := client.ZAdd(ctx, "rise:jobs:ready", goredis.Z{Score: 5, Member: "5"}).Err(); err != nil {
		t.Fatalf("ZAdd: %v", err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v (job=%v)", err, c)
	}
	if c.Name != "legacy" || c.Attempts != 2 || c.MaxAttempts != 4 {
		t.Fatalf("旧格式解析不符: %+v", c)
	}
}

// ---- v1.6.1（ADR-024）：Fencing、原子 Claim 与租约尝试次数 ----

// expireRunning 将任务的 running 租约 score 改为过去时间。
func expireRunning(t *testing.T, client *goredis.Client, id string) {
	t.Helper()
	if err := client.ZAdd(context.Background(), "rise:jobs:running", goredis.Z{
		Score: float64(time.Now().Add(-time.Minute).Unix()), Member: id,
	}).Err(); err != nil {
		t.Fatalf("伪造租约过期: %v", err)
	}
}

// 旧 Worker 的 CompleteClaimed/FailClaimed 不得删除/修改新租约任务。
func TestFencedStaleClaimRejected(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "mail", Payload: []byte(`{"to":"a"}`), MaxAttempts: 5}); err != nil {
		t.Fatal(err)
	}
	oldClaim, err := b.Claim(ctx, time.Minute)
	if err != nil || oldClaim == nil || oldClaim.ClaimToken == "" {
		t.Fatalf("Claim: %v %+v", err, oldClaim)
	}
	expireRunning(t, client, oldClaim.ID)
	if _, err := b.RequeueExpired(ctx); err != nil {
		t.Fatalf("RequeueExpired: %v", err)
	}
	newClaim, err := b.Claim(ctx, time.Minute)
	if err != nil || newClaim == nil {
		t.Fatalf("重投后 Claim: %v %v", err, newClaim)
	}
	if newClaim.ClaimToken == oldClaim.ClaimToken {
		t.Fatal("重新认领必须生成新的 ClaimToken")
	}
	if err := b.CompleteClaimed(ctx, *oldClaim); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token Complete 应 conflict: %v", err)
	}
	if err := b.FailClaimed(ctx, *oldClaim, 1, time.Now(), "old"); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token Fail 应 conflict: %v", err)
	}
	// 新租约任务仍存在，且可被新 token 正常完成
	if n := zcard(t, client, "rise:jobs:running"); n != 1 {
		t.Fatalf("旧 Worker 操作后 running=%d, want 1", n)
	}
	if err := b.CompleteClaimed(ctx, *newClaim); err != nil {
		t.Fatalf("新 token Complete 应成功: %v", err)
	}
	if n := zcard(t, client, "rise:jobs:running"); n != 0 {
		t.Fatalf("完成后 running=%d, want 0", n)
	}
}

// 租约过期累计 attempts；达到 MaxAttempts 后进入失败归档。
func TestLeaseExpiryAttemptsAndArchive(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "poison", Payload: []byte(`{"x":1}`), MaxAttempts: 2, TraceID: "trace-poison"}); err != nil {
		t.Fatal(err)
	}
	c1, err := b.Claim(ctx, time.Minute)
	if err != nil || c1 == nil {
		t.Fatalf("Claim#1: %v %v", err, c1)
	}
	if c1.Attempts != 0 {
		t.Fatalf("首次 attempts=%d, want 0", c1.Attempts)
	}
	expireRunning(t, client, c1.ID)
	n, err := b.RequeueExpired(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RequeueExpired#1 = %d, %v; want 1", n, err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil {
		t.Fatalf("Claim#2: %v %v", err, c2)
	}
	if c2.Attempts != 1 {
		t.Fatalf("过期重投后 attempts=%d, want 1", c2.Attempts)
	}
	expireRunning(t, client, c2.ID)
	n, err = b.RequeueExpired(ctx)
	if err != nil || n != 0 {
		t.Fatalf("RequeueExpired#2 = %d, %v; want 0（达到上限归档）", n, err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || failed[0].Name != "poison" || string(failed[0].Payload) != `{"x":1}` ||
		failed[0].MaxAttempts != 2 || failed[0].Error == "" || failed[0].TraceID != "trace-poison" {
		t.Fatalf("归档内容不符: %+v", failed)
	}
	if _, err := b.Claim(ctx, time.Minute); err != nil {
		t.Fatalf("归档后不应再有可认领任务: %v", err)
	}
}

// Claim 原子跳过 data 缺失的孤儿 ready 成员并继续认领下一条任务。
func TestClaimSkipsOrphanAndClaimsNext(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := client.ZAdd(ctx, "rise:jobs:ready", goredis.Z{Score: 0, Member: "999"}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "real", Payload: []byte("p"), MaxAttempts: 5}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil || c.Name != "real" {
		t.Fatalf("应跳过孤儿并认领 real: %v %+v", err, c)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != 0 {
		t.Fatalf("ready 残留 %d", n)
	}
}

// FailClaimed 归档保留 payload/failedAt 等字段，重投后可恢复。
func TestFailClaimedArchiveRoundTrip(t *testing.T) {
	ctx := context.Background()
	b, _ := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "job", Payload: []byte(`{"a":"b"}`), MaxAttempts: 1, Priority: 3, TraceID: "trace-arc"}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %v", err, c)
	}
	if err := b.FailClaimed(ctx, *c, 1, time.Now(), "boom"); err != nil {
		t.Fatalf("FailClaimed: %v", err)
	}
	failed, err := b.Failed(ctx, 10)
	if err != nil || len(failed) != 1 {
		t.Fatalf("Failed: %v %+v", err, failed)
	}
	if failed[0].Name != "job" || string(failed[0].Payload) != `{"a":"b"}` || failed[0].Error != "boom" ||
		failed[0].MaxAttempts != 1 || failed[0].Priority != 3 || failed[0].TraceID != "trace-arc" {
		t.Fatalf("归档字段不符: %+v", failed[0])
	}
	if failed[0].FailedAt.IsZero() {
		t.Fatal("FailedAt 不应为零值")
	}
	if n, err := b.RetryFailed(ctx, []string{c.ID}); err != nil || n != 1 {
		t.Fatalf("RetryFailed: %d %v", n, err)
	}
	c2, err := b.Claim(ctx, time.Minute)
	if err != nil || c2 == nil || string(c2.Payload) != `{"a":"b"}` || c2.MaxAttempts != 1 ||
		c2.TraceID != "trace-arc" {
		t.Fatalf("重投后任务不符: %v %+v", err, c2)
	}
}

// v1.7.0（ADR-025）：Lease Renewal 续期有效租约，旧 token 返回 conflict。
func TestRenewLease(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "renew", Payload: []byte("x"), MaxAttempts: 5}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %v", err, c)
	}
	// 将 running score 置为过去，续期应拉回未来
	expireRunning(t, client, c.ID)
	if err := b.RenewLease(ctx, *c, time.Minute); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	score, err := client.ZScore(ctx, "rise:jobs:running", c.ID).Result()
	if err != nil || score <= float64(time.Now().Unix()) {
		t.Fatalf("续期后 running score 应指向未来: %v score=%v", err, score)
	}
	// 重新过期并重投后，旧 token 续期必须 conflict
	expireRunning(t, client, c.ID)
	if n, err := b.RequeueExpired(ctx); err != nil || n != 1 {
		t.Fatalf("RequeueExpired=%d,%v", n, err)
	}
	if _, err := b.Claim(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := b.RenewLease(ctx, *c, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("旧 token 续期应 conflict: %v", err)
	}
	if err := b.RenewLease(ctx, queue.Claimed{ID: c.ID}, time.Minute); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("空 token 续期应 conflict: %v", err)
	}
}

// F-02：ID 由 Redis 全局自增计数器生成，两个 backend 实例共享前缀不得撞 ID。
func TestEnqueueMultiInstanceGlobalIDs(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	b1 := redisbackend.New(client)
	b2 := redisbackend.New(client)

	const perInstance = 10
	for i := 0; i < perInstance; i++ {
		if err := b1.Enqueue(ctx, queue.EnqueueSpec{Name: "a", Payload: []byte("a"), MaxAttempts: 1}); err != nil {
			t.Fatalf("b1.Enqueue: %v", err)
		}
		if err := b2.Enqueue(ctx, queue.EnqueueSpec{Name: "b", Payload: []byte("b"), MaxAttempts: 1}); err != nil {
			t.Fatalf("b2.Enqueue: %v", err)
		}
	}
	fields, err := client.HKeys(ctx, "rise:jobs:data").Result()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, f := range fields {
		if _, err := strconv.Atoi(f); err == nil {
			ids[f] = true
		}
	}
	if len(ids) != perInstance*2 {
		t.Fatalf("应生成 %d 个互不相同的数字 ID，实际 %d（%v）", perInstance*2, len(ids), ids)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != perInstance*2 {
		t.Fatalf("ready 应有 %d 条，实际 %d", perInstance*2, n)
	}
	// 全部认领：不丢不重
	got := map[string]bool{}
	for i := 0; i < perInstance*2; i++ {
		c, err := b1.Claim(ctx, time.Minute)
		if err != nil || c == nil {
			t.Fatalf("Claim #%d: %v %+v", i, err, c)
		}
		if got[c.ID] {
			t.Fatalf("重复认领 ID=%s", c.ID)
		}
		got[c.ID] = true
	}
}

// F-02：unique 冲突在分配 ID 之前返回，不消耗 seq。
func TestEnqueueUniqueConflictDoesNotConsumeSeq(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "one", Payload: []byte("1"), MaxAttempts: 1, UniqueKey: "u"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "two", Payload: []byte("2"), MaxAttempts: 1, UniqueKey: "u"}); err != nil {
		t.Fatal(err)
	}
	seq, err := client.Get(ctx, "rise:jobs:seq").Int()
	if err != nil || seq != 1 {
		t.Fatalf("unique 冲突不应消耗 seq: seq=%d err=%v", seq, err)
	}
}

// F-02：RetryFailed 复用旧 ID 后需推进 seq 下界，后续 Enqueue 不得撞上旧 ID。
func TestRetryFailedAdvancesSeq(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "old", Payload: []byte("old"), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	if err := b.FailClaimed(ctx, *c, 1, time.Now(), "boom"); err != nil {
		t.Fatalf("FailClaimed: %v", err)
	}
	// 模拟降级/迁移场景：seq 落后于已归档的旧 ID
	if err := client.Set(ctx, "rise:jobs:seq", "0", 0).Err(); err != nil {
		t.Fatal(err)
	}
	n, err := b.RetryFailed(ctx, []string{c.ID})
	if err != nil || n != 1 {
		t.Fatalf("RetryFailed=%d,%v", n, err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "new", Payload: []byte("new"), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	seq, err := client.Get(ctx, "rise:jobs:seq").Int()
	if err != nil || seq != 2 {
		t.Fatalf("重投后 seq 应推进并继续递增: seq=%d err=%v", seq, err)
	}
	fields, _ := client.HKeys(ctx, "rise:jobs:data").Result()
	found := map[string]bool{}
	for _, f := range fields {
		if _, err := strconv.Atoi(f); err == nil {
			found[f] = true
		}
	}
	if !found[c.ID] || !found["2"] || len(found) != 2 {
		t.Fatalf("重投旧任务与新任务应共存且 ID 不冲突: %v", found)
	}
}

// F-02：首次接入 Redis 计数器时从旧 data/failed 数字 ID 校准，避免新任务撞旧数据。
func TestEnqueueCalibratesLegacyIDs(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	if err := client.HSet(ctx, "rise:jobs:data", "1", `{}`, "2", `{}`).Err(); err != nil {
		t.Fatal(err)
	}
	legacyFailed := `{"ID":"5","Name":"legacy","Payload":"","Error":"","FailedAt":"2026-01-01T00:00:00Z","MaxAttempts":5,"Priority":0}`
	if err := client.RPush(ctx, "rise:jobs:failed", legacyFailed).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "new", Payload: []byte("x"), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	seq, err := client.Get(ctx, "rise:jobs:seq").Int()
	if err != nil || seq != 6 {
		t.Fatalf("首次 Enqueue 应从旧 ID 校准并生成 6: seq=%d err=%v", seq, err)
	}
}

// v1.7.4 P-06：promoteLua 按批处理（每批 200），RequeueExpired 循环清空积压。
func TestRequeueExpiredBatchesPromotedDelayed(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	const total = 250
	for i := 0; i < total; i++ {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{
			Name: "d", Payload: []byte("x"), MaxAttempts: 1, RunAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 把全部 delayed 分数改为已到期
	ids, err := client.ZRange(ctx, "rise:jobs:delayed", 0, -1).Result()
	if err != nil || len(ids) != total {
		t.Fatalf("delayed 应有 %d 条: %d %v", total, len(ids), err)
	}
	for _, id := range ids {
		if err := client.ZAdd(ctx, "rise:jobs:delayed", goredis.Z{Score: 1, Member: id}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.RequeueExpired(ctx); err != nil {
		t.Fatalf("RequeueExpired: %v", err)
	}
	if n := zcard(t, client, "rise:jobs:ready"); n != total {
		t.Fatalf("应全部提升到 ready=%d，实际 %d", total, n)
	}
	if n := zcard(t, client, "rise:jobs:delayed"); n != 0 {
		t.Fatalf("delayed 应清空，实际 %d", n)
	}
}

// v1.7.4 P-06：失败列表上限 10000（LTRIM 保留最新）。
func TestFailedListTrimmed(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	old := make([]interface{}, 0, 10000)
	for i := 0; i < 10000; i++ {
		old = append(old, `{"ID":"999999","Name":"old","Payload":"","Error":"","MaxAttempts":1,"Priority":0}`)
	}
	if err := client.RPush(ctx, "rise:jobs:failed", old...).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.Enqueue(ctx, queue.EnqueueSpec{Name: "new", Payload: []byte("p"), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	c, err := b.Claim(ctx, time.Minute)
	if err != nil || c == nil {
		t.Fatalf("Claim: %v %+v", err, c)
	}
	if err := b.FailClaimed(ctx, *c, 1, time.Now(), "boom"); err != nil {
		t.Fatalf("FailClaimed: %v", err)
	}
	n, err := client.LLen(ctx, "rise:jobs:failed").Result()
	if err != nil || n != 10000 {
		t.Fatalf("失败列表应被截断为 10000，实际 %d (%v)", n, err)
	}
	last, err := client.LIndex(ctx, "rise:jobs:failed", -1).Result()
	if err != nil || !strings.Contains(last, c.ID) {
		t.Fatalf("截断应保留最新失败任务: %s (%v)", last, err)
	}
}
