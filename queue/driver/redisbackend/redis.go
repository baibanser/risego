// Package redisbackend 实现 queue.Backend 的 Redis 驱动（v1.1，ADR-008）。
// 键设计：
//
//	rise:jobs:data      hash    id → payload JSON
//	rise:jobs:ready     zset    score = -(priority*1e15) + seq（最低分先出）
//	rise:jobs:delayed   zset    score = runAt unix（到期提升到 ready）
//	rise:jobs:running   zset    score = leaseUntil unix（过期恢复到 ready）
//	rise:jobs:unique    set     unique_key（防重复投递）
//	rise:jobs:failed    list    JSON(FailedJob)
package redisbackend

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/queue"
	goredis "github.com/redis/go-redis/v9"
)

// RedisBackend Redis 队列驱动。
type RedisBackend struct {
	client *goredis.Client
	prefix string
	seq    atomic.Int64
}

// New 构造 Redis 队列驱动。
func New(client *goredis.Client, opts ...Option) *RedisBackend {
	b := &RedisBackend{client: client, prefix: "rise:jobs:"}
	for _, f := range opts {
		f(b)
	}
	return b
}

// Option 驱动选项。
type Option func(*RedisBackend)

// WithPrefix 键前缀（默认 rise:jobs:）。
func WithPrefix(p string) Option { return func(b *RedisBackend) { b.prefix = p } }

func (b *RedisBackend) key(suffix string) string { return b.prefix + suffix }

func (b *RedisBackend) Ensure(ctx context.Context) error { return nil }

func (b *RedisBackend) Enqueue(ctx context.Context, spec queue.EnqueueSpec) error {
	id := fmt.Sprintf("%d", b.seq.Add(1))
	data := map[string]any{
		"id":       id,
		"name":     spec.Name,
		"payload":  string(spec.Payload),
		"attempts": 0,
		"max":      spec.MaxAttempts,
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "queue: payload 序列化失败")
	}
	pipe := b.client.Pipeline()
	pipe.HSet(ctx, b.key("data"), id, raw)
	if spec.UniqueKey != "" {
		added, err := pipe.SAdd(ctx, b.key("unique"), spec.UniqueKey).Result()
		if err != nil {
			return errs.Wrap(err, "internal_error", "queue: unique 检查失败")
		}
		if added == 0 {
			pipe.Discard()
			return nil // 唯一冲突 → DO NOTHING
		}
		pipe.SRem(ctx, b.key("unique"), spec.UniqueKey) // 由 Fail/Complete 清理
	}
	// ready zset：score = -(priority*1e15) + seq（大优先级先出）
	score := -(float64(spec.Priority) * 1e15) + float64(b.seq.Load())
	if spec.RunAt.After(time.Now()) {
		pipe.ZAdd(ctx, b.key("delayed"), goredis.Z{Score: float64(spec.RunAt.Unix()), Member: id})
	} else {
		pipe.ZAdd(ctx, b.key("ready"), goredis.Z{Score: score, Member: id})
	}
	pipe.HSet(ctx, b.key("data"), id, raw)
	_, err = pipe.Exec(ctx)
	if err != nil {
		return errs.Wrap(err, "internal_error", "queue: Redis 投递失败")
	}
	return nil
}

// promote 将到期 delayed 与过期 running 搬到 ready（Lua 原子）。
const promoteLua = `
local due = redis.call('zrangebyscore', KEYS[2], '-inf', ARGV[1])
for _, id in ipairs(due) do
  redis.call('zadd', KEYS[1], 0, id)
  redis.call('zrem', KEYS[2], id)
end
local expired = redis.call('zrangebyscore', KEYS[3], '-inf', ARGV[1])
for _, id in ipairs(expired) do
  redis.call('zadd', KEYS[1], 0, id)
  redis.call('zrem', KEYS[3], id)
end
return #due + #expired
`

func (b *RedisBackend) promote(ctx context.Context, now time.Time) {
	_, _ = b.client.Eval(ctx, promoteLua,
		[]string{b.key("ready"), b.key("delayed"), b.key("running")},
		now.Unix()).Result()
}

func (b *RedisBackend) Claim(ctx context.Context, lease time.Duration) (*queue.Claimed, error) {
	b.promote(ctx, time.Now())
	// zset 最低分弹出
	res, err := b.client.ZPopMin(ctx, b.key("ready"), 1).Result()
	if err != nil || len(res) == 0 {
		return nil, nil
	}
	id := fmt.Sprint(res[0].Member)
	raw, err := b.client.HGet(ctx, b.key("data"), id).Result()
	if err != nil {
		// data 被删（异常），清理 ready 残留
		b.client.ZRem(ctx, b.key("ready"), id)
		return nil, nil
	}
	var data struct {
		Name     string `json:"name"`
		Payload  string `json:"payload"`
		Attempts int    `json:"attempts"`
		Max      int    `json:"max"`
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: payload 解析失败")
	}
	leaseUntil := time.Now().Add(lease).Unix()
	b.client.ZAdd(ctx, b.key("running"), goredis.Z{Score: float64(leaseUntil), Member: id})
	return &queue.Claimed{
		ID:          id,
		Name:        data.Name,
		Payload:     []byte(data.Payload),
		Attempts:    data.Attempts,
		MaxAttempts: data.Max,
	}, nil
}

func (b *RedisBackend) Complete(ctx context.Context, id string) error {
	pipe := b.client.Pipeline()
	pipe.ZRem(ctx, b.key("running"), id)
	pipe.HDel(ctx, b.key("data"), id)
	_, err := pipe.Exec(ctx)
	return errs.Wrap(err, "internal_error", "queue: Complete 失败")
}

func (b *RedisBackend) Fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if nextAttempt >= c.MaxAttempts {
		fj := queue.FailedJob{ID: c.ID, Name: c.Name, Payload: c.Payload, Error: lastErr, FailedAt: time.Now()}
		raw, _ := json.Marshal(fj)
		pipe := b.client.Pipeline()
		pipe.ZRem(ctx, b.key("running"), c.ID)
		pipe.HDel(ctx, b.key("data"), c.ID)
		pipe.RPush(ctx, b.key("failed"), raw)
		_, err := pipe.Exec(ctx)
		return errs.Wrap(err, "internal_error", "queue: 归档失败")
	}
	// 重排到 delayed
	runAtUnix := float64(runAt.Unix())
	pipe := b.client.Pipeline()
	pipe.ZRem(ctx, b.key("running"), c.ID)
	pipe.ZAdd(ctx, b.key("delayed"), goredis.Z{Score: runAtUnix, Member: c.ID})
	_, err := pipe.Exec(ctx)
	return errs.Wrap(err, "internal_error", "queue: 重排失败")
}

func (b *RedisBackend) RequeueExpired(ctx context.Context) (int64, error) {
	b.promote(ctx, time.Now())
	return 0, nil
}

func (b *RedisBackend) Failed(ctx context.Context, limit int) ([]queue.FailedJob, error) {
	if limit <= 0 {
		limit = 50
	}
	raws, err := b.client.LRange(ctx, b.key("failed"), 0, int64(limit-1)).Result()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: 读取失败任务失败")
	}
	out := make([]queue.FailedJob, 0, len(raws))
	for _, raw := range raws {
		var fj queue.FailedJob
		if err := json.Unmarshal([]byte(raw), &fj); err == nil {
			out = append(out, fj)
		}
	}
	return out, nil
}

func (b *RedisBackend) RetryFailed(ctx context.Context, ids []string) (int64, error) {
	raws, err := b.client.LRange(ctx, b.key("failed"), 0, -1).Result()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "queue: 读取失败任务失败")
	}
	var n int64
	var keep []string
	for _, raw := range raws {
		var fj queue.FailedJob
		if err := json.Unmarshal([]byte(raw), &fj); err != nil {
			keep = append(keep, raw)
			continue
		}
		matched := false
		for _, id := range ids {
			if fj.ID == id {
				matched = true
				break
			}
		}
		if matched {
			if _, err := b.client.HSet(ctx, b.key("data"), fj.ID,
				fmt.Sprintf(`{"name":%q,"payload":%q,"attempts":0,"max":%d}`, fj.Name, string(fj.Payload), 5),
			).Result(); err != nil {
				keep = append(keep, raw)
				continue
			}
			b.client.ZAdd(ctx, b.key("ready"), goredis.Z{Score: 0, Member: fj.ID})
			n++
		} else {
			keep = append(keep, raw)
		}
	}
	if n > 0 {
		if err := b.client.Del(ctx, b.key("failed")).Err(); err != nil {
			return n, err
		}
		for _, raw := range keep {
			b.client.RPush(ctx, b.key("failed"), raw)
		}
	}
	return n, nil
}

func (b *RedisBackend) Lag(ctx context.Context) (float64, error) {
	n, err := b.client.ZCard(ctx, b.key("ready")).Result()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "queue: Lag 失败")
	}
	return float64(n), nil
}
