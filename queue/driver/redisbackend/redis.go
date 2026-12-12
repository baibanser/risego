// Package redisbackend 实现 queue.Backend 的 Redis 驱动（v1.1，ADR-008）。
// 键设计（v1.3.4 修订：attempts 持久化、unique 生命周期、promote 保留优先级）：
//
//	rise:jobs:data      hash    id → payload JSON
//	                            辅助字段 id:attempts / id:max / id:prio / id:unique / id:trace
//	                            （id:trace 为 v1.4.0 E2 的 Redis 侧贯通通道）
//	rise:jobs:ready     zset    score = -(priority*1e15) + seq（最低分先出）
//	rise:jobs:delayed   zset    score = runAt unix（到期提升到 ready，保留优先级）
//	rise:jobs:running   zset    score = leaseUntil unix（过期恢复到 ready）
//	rise:jobs:unique    set     unique_key（任务 pending/running 期间持有，
//	                                    Complete/归档时释放，重排保留）
//	rise:jobs:failed    list    JSON(FailedJob)
package redisbackend

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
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

// jobFields 任务在 data hash 中的辅助字段名。
func jobFields(id string) (attemptsKey, maxKey, prioKey, uniqueKey string) {
	return id + ":attempts", id + ":max", id + ":prio", id + ":unique"
}

// traceKey trace 字段名（v1.4.0 E2 Redis 侧；仅非空 trace 写入）。
func traceKey(id string) string { return id + ":trace" }

// jobScore ready zset 的排序分：-(priority*1e15) + seq（与 Enqueue 公式一致）。
func jobScore(priority int, id string) float64 {
	return -(float64(priority) * 1e15) + jobSeq(id)
}

// jobSeq 任务序号（id 即自增 seq 的字符串形式）；非数字 id 回退 0。
func jobSeq(id string) float64 {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0
	}
	return float64(n)
}

func (b *RedisBackend) Ensure(ctx context.Context) error { return nil }

func (b *RedisBackend) Enqueue(ctx context.Context, spec queue.EnqueueSpec) error {
	id := fmt.Sprintf("%d", b.seq.Add(1))
	raw, err := json.Marshal(map[string]string{
		"name":    spec.Name,
		"payload": string(spec.Payload),
	})
	if err != nil {
		return errs.Wrap(err, "invalid_argument", "queue: payload 序列化失败")
	}
	// unique 检查必须独立执行：管道命令未 Exec 前 Result() 不可读（v1.3.3 前的实现
	// 在 Exec 前调用 Result()，恒得零值，带 UniqueKey 的投递实际总是被丢弃）。
	if spec.UniqueKey != "" {
		added, err := b.client.SAdd(ctx, b.key("unique"), spec.UniqueKey).Result()
		if err != nil {
			return errs.Wrap(err, "internal_error", "queue: unique 检查失败")
		}
		if added == 0 {
			return nil // 唯一冲突 → DO NOTHING
		}
	}
	attemptsKey, maxKey, prioKey, uniqueKey := jobFields(id)
	pipe := b.client.Pipeline()
	fields := []any{id, raw,
		attemptsKey, 0, maxKey, spec.MaxAttempts, prioKey, spec.Priority, uniqueKey, spec.UniqueKey}
	if spec.TraceID != "" {
		// trace 仅非空时写入（Hash 字段缺省即空串，Claim 侧按空处理）。
		fields = append(fields, traceKey(id), spec.TraceID)
	}
	pipe.HSet(ctx, b.key("data"), fields...)
	if spec.RunAt.After(time.Now()) {
		pipe.ZAdd(ctx, b.key("delayed"), goredis.Z{Score: float64(spec.RunAt.Unix()), Member: id})
	} else {
		pipe.ZAdd(ctx, b.key("ready"), goredis.Z{Score: jobScore(spec.Priority, id), Member: id})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		// 投递失败回滚 unique 占位，避免键泄漏阻塞后续同键投递。
		if spec.UniqueKey != "" {
			_ = b.client.SRem(ctx, b.key("unique"), spec.UniqueKey).Err()
		}
		return errs.Wrap(err, "internal_error", "queue: Redis 投递失败")
	}
	return nil
}

// promote 将到期 delayed 与过期 running 搬回 ready（Lua 原子）。
// 返回 (due, expired) 计数；score 按 data hash 中的 prio 重算，保留优先级
// （旧实现统一 zadd 0，导致重投任务插队）。prio 字段缺失回退 0（兼容存量数据）。
const promoteLua = `
local due = redis.call('zrangebyscore', KEYS[2], '-inf', ARGV[1])
for _, id in ipairs(due) do
  local p = redis.call('hget', KEYS[4], id .. ':prio')
  if not p then p = 0 end
  redis.call('zadd', KEYS[1], -tonumber(p) * 1e15 + tonumber(id), id)
  redis.call('zrem', KEYS[2], id)
end
local expired = redis.call('zrangebyscore', KEYS[3], '-inf', ARGV[1])
for _, id in ipairs(expired) do
  local p = redis.call('hget', KEYS[4], id .. ':prio')
  if not p then p = 0 end
  redis.call('zadd', KEYS[1], -tonumber(p) * 1e15 + tonumber(id), id)
  redis.call('zrem', KEYS[3], id)
end
return {#due, #expired}
`

func (b *RedisBackend) promote(ctx context.Context, now time.Time) (due, expired int64, err error) {
	res, err := b.client.Eval(ctx, promoteLua,
		[]string{b.key("ready"), b.key("delayed"), b.key("running"), b.key("data")},
		now.Unix()).Result()
	if err != nil {
		return 0, 0, errs.Wrap(err, "internal_error", "queue: Redis promote 失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) != 2 {
		return 0, 0, nil
	}
	d, _ := arr[0].(int64)
	e, _ := arr[1].(int64)
	return d, e, nil
}

func (b *RedisBackend) Claim(ctx context.Context, lease time.Duration) (*queue.Claimed, error) {
	if _, _, err := b.promote(ctx, time.Now()); err != nil {
		return nil, err
	}
	res, err := b.client.ZPopMin(ctx, b.key("ready"), 1).Result()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: Claim 失败")
	}
	if len(res) == 0 {
		return nil, nil
	}
	id := fmt.Sprint(res[0].Member)
	attemptsKey, maxKey, _, _ := jobFields(id)
	vals, err := b.client.HMGet(ctx, b.key("data"), id, attemptsKey, maxKey, traceKey(id)).Result()
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: 读取任务失败")
	}
	if vals[0] == nil {
		// data 被删（异常），清理 ready 残留
		b.client.ZRem(ctx, b.key("ready"), id)
		return nil, nil
	}
	// attempts/max 优先取辅助字段；旧格式（字段内嵌 JSON）作为回退，兼容升级中的存量任务。
	var data struct {
		Name     string `json:"name"`
		Payload  string `json:"payload"`
		Attempts int    `json:"attempts"`
		Max      int    `json:"max"`
	}
	if err := json.Unmarshal([]byte(fmt.Sprint(vals[0])), &data); err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: payload 解析失败")
	}
	attempts := data.Attempts
	if v := vals[1]; v != nil {
		if n, err := strconv.Atoi(fmt.Sprint(v)); err == nil {
			attempts = n
		}
	}
	max := data.Max
	if v := vals[2]; v != nil {
		if n, err := strconv.Atoi(fmt.Sprint(v)); err == nil {
			max = n
		}
	}
	traceID := ""
	if v := vals[3]; v != nil {
		traceID = fmt.Sprint(v)
	}
	leaseUntil := time.Now().Add(lease).Unix()
	if err := b.client.ZAdd(ctx, b.key("running"), goredis.Z{Score: float64(leaseUntil), Member: id}).Err(); err != nil {
		return nil, errs.Wrap(err, "internal_error", "queue: 认领失败")
	}
	return &queue.Claimed{
		ID:          id,
		Name:        data.Name,
		Payload:     []byte(data.Payload),
		Attempts:    attempts,
		MaxAttempts: max,
		TraceID:     traceID,
	}, nil
}

// releasePipe 组装任务清理命令（ZRem running + HDel data 辅助字段 + SRem unique）。
func (b *RedisBackend) releasePipe(ctx context.Context, pipe goredis.Pipeliner, id string) {
	attemptsKey, maxKey, prioKey, uniqueKey := jobFields(id)
	pipe.ZRem(ctx, b.key("running"), id)
	pipe.HDel(ctx, b.key("data"), id, attemptsKey, maxKey, prioKey, uniqueKey, traceKey(id))
	if uk, err := b.client.HGet(ctx, b.key("data"), uniqueKey).Result(); err == nil && uk != "" {
		pipe.SRem(ctx, b.key("unique"), uk)
	}
}

func (b *RedisBackend) Complete(ctx context.Context, id string) error {
	pipe := b.client.Pipeline()
	b.releasePipe(ctx, pipe, id)
	if _, err := pipe.Exec(ctx); err != nil {
		return errs.Wrap(err, "internal_error", "queue: Complete 失败")
	}
	return nil
}

func (b *RedisBackend) Fail(ctx context.Context, c queue.Claimed, nextAttempt int, runAt time.Time, lastErr string) error {
	if nextAttempt >= c.MaxAttempts {
		prioKey, _, _, _ := jobFields(c.ID)
		prio := 0
		if v, err := b.client.HGet(ctx, b.key("data"), prioKey).Int(); err == nil {
			prio = v
		}
		fj := queue.FailedJob{
			ID:          c.ID,
			Name:        c.Name,
			Payload:     c.Payload,
			Error:       lastErr,
			FailedAt:    time.Now(),
			MaxAttempts: c.MaxAttempts,
			Priority:    prio,
		}
		raw, err := json.Marshal(fj)
		if err != nil {
			return errs.Wrap(err, "internal_error", "queue: 失败任务序列化失败")
		}
		pipe := b.client.Pipeline()
		b.releasePipe(ctx, pipe, c.ID)
		pipe.RPush(ctx, b.key("failed"), raw)
		if _, err := pipe.Exec(ctx); err != nil {
			return errs.Wrap(err, "internal_error", "queue: 归档失败")
		}
		return nil
	}
	// 重排到 delayed：attempts 必须持久化，否则 nextAttempt 丢失、
	// 任务无限重试、永不入档（v1.3.3 前缺陷，对齐 PG postgres.go Fail 语义）。
	attemptsKey, _, _, _ := jobFields(c.ID)
	pipe := b.client.Pipeline()
	pipe.ZRem(ctx, b.key("running"), c.ID)
	pipe.HSet(ctx, b.key("data"), attemptsKey, nextAttempt)
	pipe.ZAdd(ctx, b.key("delayed"), goredis.Z{Score: float64(runAt.Unix()), Member: c.ID})
	if _, err := pipe.Exec(ctx); err != nil {
		return errs.Wrap(err, "internal_error", "queue: 重排失败")
	}
	return nil
}

func (b *RedisBackend) RequeueExpired(ctx context.Context) (int64, error) {
	_, expired, err := b.promote(ctx, time.Now())
	return expired, err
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
		if !matched {
			keep = append(keep, raw)
			continue
		}
		max := fj.MaxAttempts
		if max <= 0 {
			max = 5 // 与 Dispatch 默认一致（queue.go MaxAttempts 默认 5）；兼容旧归档数据
		}
		blob, err := json.Marshal(map[string]string{
			"name":    fj.Name,
			"payload": string(fj.Payload),
		})
		if err != nil {
			keep = append(keep, raw)
			continue
		}
		attemptsKey, maxKey, prioKey, uniqueKey := jobFields(fj.ID)
		pipe := b.client.Pipeline()
		pipe.HSet(ctx, b.key("data"), fj.ID, blob,
			attemptsKey, 0, maxKey, max, prioKey, fj.Priority, uniqueKey, "")
		pipe.ZAdd(ctx, b.key("ready"), goredis.Z{Score: jobScore(fj.Priority, fj.ID), Member: fj.ID})
		if _, err := pipe.Exec(ctx); err != nil {
			keep = append(keep, raw)
			continue
		}
		n++
	}
	if n > 0 {
		// 重建 failed list：TxPipeline 保证 Del 与 RPush 一起生效，降低并发归档丢数据窗口。
		pipe := b.client.TxPipeline()
		pipe.Del(ctx, b.key("failed"))
		for _, raw := range keep {
			pipe.RPush(ctx, b.key("failed"), raw)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return n, errs.Wrap(err, "internal_error", "queue: 失败列表重建失败")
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
