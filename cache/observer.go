package cache

import (
	"context"
	"time"
)

// Observer 缓存数据操作观测回调（v1.7.15）：op 为 get/set/delete/exists/incr/expire；
// hit 仅在 get（err==nil 为 true，Miss 为 false）与 exists 上有效；err 为底层错误。
// 回调在调用方 goroutine 同步执行，实现必须并发安全且快速返回。
type Observer interface {
	ObserveCache(op, key string, hit bool, err error)
}

// ObserverFunc 函数适配器。
type ObserverFunc func(op, key string, hit bool, err error)

// ObserveCache 实现 Observer。
func (f ObserverFunc) ObserveCache(op, key string, hit bool, err error) { f(op, key, hit, err) }

// WithObserver 包装 Store 并在每次数据操作后回调 Observer（不改变返回值）。
// 返回的 Store 仅转发 Store 数据操作（如需锁请保留原始 Store）。
func WithObserver(store Store, obs Observer) Store {
	if store == nil || obs == nil {
		return store
	}
	return &observedStore{base: store, obs: obs}
}

type observedStore struct {
	base Store
	obs  Observer
}

func (o *observedStore) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := o.base.Get(ctx, key)
	o.obs.ObserveCache("get", key, err == nil, err)
	return v, err
}

func (o *observedStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	err := o.base.Set(ctx, key, val, ttl)
	o.obs.ObserveCache("set", key, false, err)
	return err
}

func (o *observedStore) Delete(ctx context.Context, key string) error {
	err := o.base.Delete(ctx, key)
	o.obs.ObserveCache("delete", key, false, err)
	return err
}

func (o *observedStore) Exists(ctx context.Context, key string) (bool, error) {
	ok, err := o.base.Exists(ctx, key)
	o.obs.ObserveCache("exists", key, ok, err)
	return ok, err
}

func (o *observedStore) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	n, err := o.base.Incr(ctx, key, delta)
	o.obs.ObserveCache("incr", key, false, err)
	return n, err
}

func (o *observedStore) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	ok, err := o.base.Expire(ctx, key, ttl)
	o.obs.ObserveCache("expire", key, ok, err)
	return ok, err
}
