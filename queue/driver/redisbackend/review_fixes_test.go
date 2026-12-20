package redisbackend_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/queue"
	goredis "github.com/redis/go-redis/v9"
)

// 回归 P-10：Redis ClaimBatch 单次 Lua 完成 promote + 批量认领，保持优先级且 token 唯一。
func TestRedisClaimBatchPromotesAndClaims(t *testing.T) {
	ctx := context.Background()
	b, client := newTestBackend(t)
	now := time.Now()
	for _, c := range []struct {
		name string
		prio int
		at   time.Time
	}{
		{"low", 1, now.Add(-time.Second)},
		{"mid", 5, now.Add(-time.Second)},
		{"high", 9, now.Add(-time.Second)},
		{"delayed", 10, now.Add(time.Hour)},
	} {
		if err := b.Enqueue(ctx, queue.EnqueueSpec{
			Name: c.name, Payload: []byte("{}"), RunAt: c.at, MaxAttempts: 1, Priority: c.prio,
		}); err != nil {
			t.Fatalf("Enqueue %s: %v", c.name, err)
		}
	}
	// 人为把 delayed 分数改为过去触发 promote
	if err := client.ZAdd(ctx, "rise:jobs:delayed", goredis.Z{
		Score: float64(now.Add(-time.Second).Unix()), Member: "4",
	}).Err(); err != nil {
		t.Fatal(err)
	}
	items, err := b.ClaimBatch(ctx, time.Minute, 2)
	if err != nil || len(items) != 2 {
		t.Fatalf("ClaimBatch: %d %v", len(items), err)
	}
	if items[0].Name != "delayed" || items[1].Name != "high" {
		t.Fatalf("批量认领应提升 delayed 并按优先级返回: %+v", items)
	}
	if items[0].ClaimToken == "" || items[1].ClaimToken == "" || items[0].ClaimToken == items[1].ClaimToken {
		t.Fatalf("ClaimToken 应唯一非空: %q %q", items[0].ClaimToken, items[1].ClaimToken)
	}
	if n := client.ZCard(ctx, "rise:jobs:delayed").Val(); n != 0 {
		t.Fatalf("delayed 提升后应清空: %d", n)
	}
	rest, err := b.ClaimBatch(ctx, time.Minute, 10)
	if err != nil || len(rest) != 2 || rest[0].Name != "mid" || rest[1].Name != "low" {
		t.Fatalf("剩余任务顺序异常: %+v %v", rest, err)
	}
	// 空队列
	if none, err := b.ClaimBatch(ctx, time.Minute, 5); err != nil || len(none) != 0 {
		t.Fatalf("空队列 ClaimBatch: %v %v", none, err)
	}
}
