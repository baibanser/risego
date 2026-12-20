package cache

import (
	"context"
	"math"
	"math/rand/v2"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// JitterOption 配置 WithJitter。
type JitterOption func(*jitterStore)

// WithJitterRand 注入 [0,1) 随机源（测试确定性）。
func WithJitterRand(fn func() float64) JitterOption {
	return func(j *jitterStore) {
		if fn != nil {
			j.rnd = fn
		}
	}
}

type jitterStore struct {
	base  Store
	ratio float64
	rnd   func() float64
}

// WithJitter 包装 Store，对正 TTL 在 ±ratio 范围内随机抖动（v1.7.15），
// 缓解大量键同刻过期造成的缓存雪崩；Forever/非正 TTL 保持不变。
// ratio 须在 (0, 0.5]；返回的 Store 仅实现数据操作（锁请使用原始 Store）。
func WithJitter(store Store, ratio float64, opts ...JitterOption) (Store, error) {
	if store == nil {
		return nil, errs.NewError("invalid_argument", "cache: WithJitter 需要非 nil Store")
	}
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio <= 0 || ratio > 0.5 {
		return nil, errs.NewError("invalid_argument", "cache: jitter ratio 须在 (0, 0.5] 范围内")
	}
	j := &jitterStore{base: store, ratio: ratio, rnd: rand.Float64}
	for _, f := range opts {
		f(j)
	}
	return j, nil
}

func (j *jitterStore) jitterTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 || ttl == Forever {
		return ttl
	}
	// 均匀分布于 [1-ratio, 1+ratio]
	factor := 1 - j.ratio + 2*j.ratio*j.rnd()
	if math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return 1
	}
	v := float64(ttl) * factor
	if math.IsInf(v, 0) || v >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	out := time.Duration(v)
	if out <= 0 {
		return 1
	}
	return out
}

func (j *jitterStore) Get(ctx context.Context, key string) ([]byte, error) {
	return j.base.Get(ctx, key)
}

func (j *jitterStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	return j.base.Set(ctx, key, val, j.jitterTTL(ttl))
}

func (j *jitterStore) Delete(ctx context.Context, key string) error {
	return j.base.Delete(ctx, key)
}

func (j *jitterStore) Exists(ctx context.Context, key string) (bool, error) {
	return j.base.Exists(ctx, key)
}

func (j *jitterStore) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	return j.base.Incr(ctx, key, delta)
}

func (j *jitterStore) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return j.base.Expire(ctx, key, j.jitterTTL(ttl))
}
