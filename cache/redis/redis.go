package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/cachekey"
	goredis "github.com/redis/go-redis/v9"
)

// Store Redis 缓存驱动（生产默认）。
// 故障策略：报错而非静默降级（文档 05 §2.2 已定）。
type Store struct {
	client *goredis.Client
}

// New 构造 Redis 驱动。
func New(client *goredis.Client) *Store { return &Store{client: client} }

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return nil, err
	}
	raw, err := s.client.Get(ctx, key).Bytes()
	if err != nil {
		if err == goredis.Nil {
			return nil, errs.ErrMiss
		}
		// 故障：报错不静默（文档 05 §2.2）
		return nil, errs.Wrap(err, "internal_error", "cache: Redis 读取失败")
	}
	return raw, nil
}

func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	var exp time.Duration
	if ttl != cache.Forever {
		if ttl <= 0 {
			return errs.NewError("invalid_argument", "cache: TTL 必须显式为正数或 cache.Forever")
		}
		exp = ttl
	} // Forever → 无过期
	if err := s.client.Set(ctx, key, val, exp).Err(); err != nil {
		return errs.Wrap(err, "internal_error", "cache: Redis 写入失败")
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	if err := s.client.Del(ctx, key).Err(); err != nil {
		return errs.Wrap(err, "internal_error", "cache: Redis 删除失败")
	}
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	n, err := s.client.Exists(ctx, key).Result()
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache: Redis Exists 失败")
	}
	return n > 0, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return 0, err
	}
	n, err := s.client.IncrBy(ctx, key, delta).Result()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "cache: Redis Incr 失败")
	}
	return n, nil
}

func (s *Store) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	if ttl == cache.Forever {
		// Forever → PERSIST 清除过期 = 永久（三驱动统一语义；原实现把 -1
		// 传给 go-redis 导致键立即删除，Q3 修复）
		ok, err := s.client.Persist(ctx, key).Result()
		if err != nil {
			return false, errs.Wrap(err, "internal_error", "cache: Redis Expire 失败")
		}
		return ok, nil
	}
	if ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache: TTL 非法")
	}
	ok, err := s.client.Expire(ctx, key, ttl).Result()
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache: Redis Expire 失败")
	}
	return ok, nil
}

// AcquireLock SET NX PX + 持有者 token（总纲 §9.1）。
func (s *Store) AcquireLock(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if ttl <= 0 || ttl < time.Millisecond {
		return "", false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
	}
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return "", false, kerr
	}
	token := newToken()
	ok, err := s.client.SetNX(ctx, lockKey, token, ttl).Result()
	if err != nil {
		return "", false, errs.Wrap(err, "internal_error", "cache: Redis 加锁失败")
	}
	return token, ok, nil
}

// ReleaseLock Lua 校验持有者再释放（防误删他人锁）。
func (s *Store) ReleaseLock(ctx context.Context, key, token string) error {
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return kerr
	}
	const lua = `if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("del", KEYS[1]) else return 0 end`
	res, err := s.client.Eval(ctx, lua, []string{lockKey}, token).Result()
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache: Redis 释放锁失败")
	}
	if n, _ := res.(int64); n == 0 {
		return errs.NewError("conflict", "cache: 锁已被他人持有或已过期")
	}
	return nil
}

// ExtendLock Lua 校验持有者后 PEXPIRE（Q4，LockExtender）。
func (s *Store) ExtendLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if ttl <= 0 || ttl < time.Millisecond {
		return false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
	}
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return false, kerr
	}
	const lua = `if redis.call("get", KEYS[1]) == ARGV[1] then return redis.call("pexpire", KEYS[1], ARGV[2]) else return 0 end`
	res, err := s.client.Eval(ctx, lua, []string{lockKey}, token, ttl.Milliseconds()).Result()
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache: Redis 续期失败")
	}
	return res.(int64) == 1, nil
}

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
