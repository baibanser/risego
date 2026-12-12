// Package cache 是缓存抽象（文档 04 无关、总纲 §9.1）：
// Memory 与 Redis MUST 共享同一 Codec 保证行为一致；
// Miss 返回 errs.ErrMiss 哨兵（MUST NOT 用 nil 值表示）；
// TTL 必须显式传入（cache.Forever 为显式常量，禁止默认永久）；
// Redis 故障降级策略：报错而非静默（文档 05 §2.2 已定）。
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/baibanser/risego/errs"
	"golang.org/x/sync/singleflight"
)

// Forever 显式永久常量：Set 传此值表示不过期。
const Forever time.Duration = -1

// Store 缓存接口（P4 解耦边界）。
type Store interface {
	Get(ctx context.Context, key string) ([]byte, error) // 未命中 → errs.ErrMiss
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
	// Incr 原子递增整数值：保留键既有 TTL；键不存在或已过期 → 从 0 起算，
	// 结果键无 TTL（对齐 Redis INCRBY）。存量值须为十进制整数文本。
	Incr(ctx context.Context, key string, delta int64) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// LockStore 分布式锁能力（Memory/Redis/Database 实现）。
type LockStore interface {
	AcquireLock(ctx context.Context, key string, ttl time.Duration) (token string, ok bool, err error)
	ReleaseLock(ctx context.Context, key, token string) error
}

// LockExtender 锁续期能力（Q4，可选实现）：schedule 持锁期间自动续期。
// 校验 token 后把锁 TTL 重置为 ttl；锁不存在/非持有者 → (false, nil)。
// 用可选接口而非扩展现有 LockStore，避免破坏外部实现（v1.3.x 无 BREAKING）。
type LockExtender interface {
	ExtendLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
}

var keyPartRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Key 规范（总纲 §9.1）：模块:实体:标识[:版本]，如 user:100:v2。
func Key(parts ...string) (string, error) {
	if len(parts) == 0 {
		return "", errs.NewError("invalid_argument", "cache: Key 需要至少一段")
	}
	for _, p := range parts {
		if !keyPartRe.MatchString(p) {
			return "", errs.NewError("invalid_argument", fmt.Sprintf("cache: 非法 Key 段 %q", p))
		}
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ":"
		}
		out += p
	}
	return out, nil
}

// MustKey 同 Key，非法段 panic（编程错误）。
func MustKey(parts ...string) string {
	k, err := Key(parts...)
	if err != nil {
		panic(err)
	}
	return k
}

// Codec 序列化接口（默认 JSON；Memory/Redis 共享）。
type Codec interface {
	Encode(v any) ([]byte, error)
	Decode(data []byte, dst any) error
}

// JSONCodec 默认编解码器。
type JSONCodec struct{}

func (JSONCodec) Encode(v any) ([]byte, error) { return json.Marshal(v) }
func (JSONCodec) Decode(data []byte, dst any) error {
	return json.Unmarshal(data, dst)
}

type codecOpt struct{ codec Codec }

// CodecOption 覆盖默认 JSON 编解码。
type CodecOption func(*codecOpt)

// WithCodec 自定义编解码器。
func WithCodec(c Codec) CodecOption { return func(o *codecOpt) { o.codec = c } }

func codecOf(opts []CodecOption) Codec {
	o := codecOpt{}
	for _, f := range opts {
		f(&o)
	}
	if o.codec != nil {
		return o.codec
	}
	return JSONCodec{}
}

// Get 泛型读取（D12：包级泛型函数）；未命中 → errs.ErrMiss。
func Get[T any](ctx context.Context, store Store, key string, opts ...CodecOption) (T, error) {
	var zero T
	raw, err := store.Get(ctx, key)
	if err != nil {
		return zero, err
	}
	var out T
	if err := codecOf(opts).Decode(raw, &out); err != nil {
		return zero, errs.Wrap(err, "internal_error", "cache: 反序列化失败")
	}
	return out, nil
}

// Set 泛型写入；ttl 必须显式（含 cache.Forever）。
func Set[T any](ctx context.Context, store Store, key string, val T, ttl time.Duration, opts ...CodecOption) error {
	raw, err := codecOf(opts).Encode(val)
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache: 序列化失败")
	}
	return store.Set(ctx, key, raw, ttl)
}

// Remember 防击穿读取（singleflight）：未命中时调用 fn 计算并缓存。
// fn 返回错误 → 向上返回且不缓存错误值。
func Remember[T any](ctx context.Context, store Store, key string, ttl time.Duration, fn func(ctx context.Context) (T, error), opts ...CodecOption) (T, error) {
	v, err, _ := rememberGroup.Do(key, func() (any, error) {
		cached, err := Get[T](ctx, store, key, opts...)
		if err == nil {
			return cached, nil
		}
		if !errors.Is(err, errs.ErrMiss) {
			return nil, err // Redis 故障：报错不静默（文档 05 §2.2）
		}
		computed, err := fn(ctx)
		if err != nil {
			return nil, err
		}
		if err := Set(ctx, store, key, computed, ttl, opts...); err != nil {
			return nil, err
		}
		return computed, nil
	})
	if err != nil {
		var zero T
		return zero, err
	}
	out, _ := v.(T)
	return out, nil
}

// Lock 分布式锁：store 须实现 LockStore。
// release 幂等（重复调用安全）；ttl 到期自动释放防死锁。
func Lock(ctx context.Context, store LockStore, key string, ttl time.Duration) (release func(), err error) {
	token, ok, err := store.AcquireLock(ctx, key, ttl)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errs.NewError("conflict", "cache: 锁被占用")
	}
	var once sync.Once
	return func() {
		once.Do(func() { _ = store.ReleaseLock(context.WithoutCancel(ctx), key, token) })
	}, nil
}

// rememberGroup 进程内单飞组（防缓存击穿）。
var rememberGroup singleflight.Group
