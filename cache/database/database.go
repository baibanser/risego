// Package database 实现 cache.Store 的 PostgreSQL 驱动（v1.1.x）。
// 表 rise_cache（幂等建表）；过期惰性删除。
// LockStore 使用独立 rise_cache_locks 表与 __risego:lock: 物理键前缀；
// 普通数据方法拒绝 __risego: 保留前缀，锁键与业务缓存键彻底隔离。
// 锁方法不会自动建表：首次升级使用锁前必须调用 Store.Ensure(ctx) 或在 SQL 迁移中创建
// rise_cache_locks（key VARCHAR(512) PRIMARY KEY, value BYTEA NOT NULL, expires_at TIMESTAMPTZ）。
// 物理键 = "__risego:lock:"(14 字节) + 逻辑 key，因此逻辑 key 最长 498 字节。
package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/cachekey"
)

// Store cache PostgreSQL 驱动。
type Store struct {
	db *database.DB
}

// New 构造 cache database 驱动。
func New(db *database.DB) *Store {
	return &Store{db: db}
}

const (
	cacheTable     = "rise_cache"
	cacheLockTable = "rise_cache_locks"
	minLockTTL     = time.Millisecond
)

func execCount(ctx context.Context, db *database.DB, table, sqlStr string, args ...any) (int64, error) {
	tag, err := db.ExecObserved(ctx, table, sqlStr, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Ensure 建表（幂等）。
func (s *Store) Ensure(ctx context.Context) error {
	_, err := s.db.ExecObserved(ctx, cacheTable, `CREATE TABLE IF NOT EXISTS "rise_cache" (
  key VARCHAR(512) PRIMARY KEY,
  value BYTEA NOT NULL,
  expires_at TIMESTAMPTZ)`)
	if err != nil {
		return wrapKeep(err, "cache/database: 建表失败")
	}
	_, err = s.db.ExecObserved(ctx, cacheLockTable, `CREATE TABLE IF NOT EXISTS "rise_cache_locks" (
  key VARCHAR(512) PRIMARY KEY,
  value BYTEA NOT NULL,
  expires_at TIMESTAMPTZ)`)
	if err != nil {
		return wrapKeep(err, "cache/database: 建锁表失败")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return nil, err
	}
	// 过期比较用参数绑定（time.Now），与 expires_at 时区一致
	rows, err := s.db.QueryObserved(ctx, cacheTable, `SELECT value FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`, key, time.Now().UTC())
	if err != nil {
		return nil, wrapKeep(err, "cache/database: 读取失败")
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, wrapKeep(err, "cache/database: 读取失败")
		}
		return nil, errs.ErrMiss
	}
	var raw []byte
	if err := rows.Scan(&raw); err != nil {
		return nil, wrapKeep(err, "cache/database: 读取失败")
	}
	return raw, nil
}

func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	if ttl != cache.Forever && ttl <= 0 {
		return errs.NewError("invalid_argument", "cache/database: TTL 必须显式为正数或 cache.Forever")
	}
	if ttl == cache.Forever {
		if _, err := execCount(ctx, s.db, cacheTable, `INSERT INTO "rise_cache" (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = $2, expires_at = NULL`, key, val); err != nil {
			return wrapKeep(err, "cache/database: 写入失败")
		}
		return nil
	}
	exp := time.Now().UTC().Add(ttl)
	_, err := execCount(ctx, s.db, cacheTable, `INSERT INTO "rise_cache" (key, value, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET value = $2, expires_at = $3`, key, val, exp)
	if err != nil {
		return wrapKeep(err, "cache/database: 写入失败")
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return err
	}
	_, err := execCount(ctx, s.db, cacheTable, `DELETE FROM "rise_cache" WHERE key = $1`, key)
	if err != nil {
		return wrapKeep(err, "cache/database: 删除失败")
	}
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	rows, err := s.db.QueryObserved(ctx, cacheTable, `SELECT 1 FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`, key, time.Now().UTC())
	if err != nil {
		return false, wrapKeep(err, "cache/database: Exists 失败")
	}
	defer rows.Close()
	if rows.Next() {
		return true, nil
	}
	if err := rows.Err(); err != nil {
		return false, wrapKeep(err, "cache/database: Exists 失败")
	}
	return false, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return 0, err
	}
	// 语义（三驱动统一，Q3）：保留既有 TTL；键不存在或已过期 → 从 0 起算，
	// 新键无 TTL（对齐 Redis INCRBY）。单语句原子递增。
	// bytea ↔ 十进制文本转换走 convert_from/convert_to（原 ::text 取到 \x 转义串）。
	now := time.Now().UTC()
	rows, err := s.db.QueryObserved(ctx, cacheTable, `INSERT INTO "rise_cache" (key, value, expires_at) VALUES ($1, $2, NULL)
ON CONFLICT (key) DO UPDATE SET
  value = CASE
    WHEN "rise_cache".expires_at IS NOT NULL AND "rise_cache".expires_at <= $4 THEN $2
    ELSE convert_to((convert_from("rise_cache".value, 'UTF8')::bigint + $3)::text, 'UTF8') END,
  expires_at = CASE
    WHEN "rise_cache".expires_at IS NOT NULL AND "rise_cache".expires_at <= $4 THEN NULL
    ELSE "rise_cache".expires_at END
RETURNING convert_from("rise_cache".value, 'UTF8')::bigint`,
		key, []byte(strconv.FormatInt(delta, 10)), delta, now)
	if err != nil {
		return 0, wrapKeep(err, "cache/database: Incr 失败")
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, wrapKeep(err, "cache/database: Incr 失败")
		}
		return 0, errs.NewError("internal_error", "cache/database: Incr 返回空")
	}
	var n int64
	if err := rows.Scan(&n); err != nil {
		return 0, wrapKeep(err, "cache/database: Incr 失败")
	}
	return n, nil
}

func (s *Store) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if err := cachekey.ValidateDataKey(key); err != nil {
		return false, err
	}
	if ttl == cache.Forever {
		// Forever → 清除过期 = 永久（三驱动统一语义）
		n, err := execCount(ctx, s.db, cacheTable, `UPDATE "rise_cache" SET expires_at = NULL WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`,
			key, time.Now().UTC())
		if err != nil {
			return false, wrapKeep(err, "cache/database: Expire 失败")
		}
		return n > 0, nil
	}
	if ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache/database: TTL 非法")
	}
	n, err := execCount(ctx, s.db, cacheTable, `UPDATE "rise_cache" SET expires_at = $1 WHERE key = $2
AND (expires_at IS NULL OR expires_at > $3)`,
		time.Now().UTC().Add(ttl), key, time.Now().UTC())
	if err != nil {
		return false, wrapKeep(err, "cache/database: Expire 失败")
	}
	return n > 0, nil
}

// ---- LockStore：独立 rise_cache_locks 表 + __risego:lock: 物理键前缀 ----
// 升级提示：本表不会在 AcquireLock/ReleaseLock/ExtendLock 中自动创建，先 Ensure 或执行等价迁移 DDL。

// AcquireLock 清理过期占位后 INSERT ON CONFLICT DO NOTHING（RowsAffected 判定）。
func (s *Store) AcquireLock(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if ttl < minLockTTL {
		return "", false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
	}
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return "", false, kerr
	}
	if _, err := execCount(ctx, s.db, cacheLockTable, `DELETE FROM "rise_cache_locks" WHERE key = $1
AND expires_at IS NOT NULL AND expires_at <= $2`, lockKey, time.Now().UTC()); err != nil {
		return "", false, wrapKeep(err, "cache/database: 加锁失败")
	}
	token := newToken()
	n, err := execCount(ctx, s.db, cacheLockTable, `INSERT INTO "rise_cache_locks" (key, value, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (key) DO NOTHING`,
		lockKey, []byte(token), time.Now().UTC().Add(ttl))
	if err != nil {
		return "", false, wrapKeep(err, "cache/database: 加锁失败")
	}
	if n == 0 {
		return "", false, nil // 已被其他实例持有
	}
	return token, true, nil
}

// ReleaseLock 按 token 删除；0 行 → conflict（与 memory/redis 驱动语义一致）。
func (s *Store) ReleaseLock(ctx context.Context, key, token string) error {
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return kerr
	}
	n, err := execCount(ctx, s.db, cacheLockTable, `DELETE FROM "rise_cache_locks" WHERE key = $1 AND value = $2`,
		lockKey, []byte(token))
	if err != nil {
		return wrapKeep(err, "cache/database: 释放锁失败")
	}
	if n == 0 {
		return errs.NewError("conflict", "cache: 锁已被他人持有或已过期")
	}
	return nil
}

// ExtendLock 校验 token 后重置过期时间（Q4，LockExtender）。
func (s *Store) ExtendLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if ttl < minLockTTL {
		return false, errs.NewError("invalid_argument", "cache: 锁 TTL 必须为正数且至少 1ms")
	}
	lockKey, kerr := cachekey.LockKey(key)
	if kerr != nil {
		return false, kerr
	}
	n, err := execCount(ctx, s.db, cacheLockTable, `UPDATE "rise_cache_locks" SET expires_at = $1 WHERE key = $2 AND value = $3
AND (expires_at IS NULL OR expires_at > $4)`,
		time.Now().UTC().Add(ttl), lockKey, []byte(token), time.Now().UTC())
	if err != nil {
		return false, wrapKeep(err, "cache/database: 续期失败")
	}
	return n > 0, nil
}

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
