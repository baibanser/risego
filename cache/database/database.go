// Package database 实现 cache.Store 的 PostgreSQL/SQLite 驱动（v1.1.x）。
// 表 rise_cache（幂等建表）；过期惰性删除。
// MySQL 不支持（包口径与实现一致，Q3 起显式报错）。
// LockStore（Q3）复用 rise_cache 表：锁键带 lock: 前缀（与 cache/redis
// 命名一致），数据键与锁键共享表，调用方传入的缓存 key 不得以 lock: 开头。
package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// Store cache PostgreSQL/SQLite 驱动。
type Store struct {
	db *database.DB
}

// q 标识符引号（方言感知，ADR-012）。
func (s *Store) q(name string) string {
	q, err := database.QuoteIdent(name, s.db.Dialect())
	if err != nil {
		panic(err)
	}
	return q
}

// New 构造 cache database 驱动。
func New(db *database.DB) *Store {
	return &Store{db: db}
}

// Ensure 建表（幂等）。
func (s *Store) Ensure(ctx context.Context) error {
	_, err := s.db.Raw(ctx, `CREATE TABLE IF NOT EXISTS "rise_cache" (
  key VARCHAR(512) PRIMARY KEY,
  value BYTEA NOT NULL,
  expires_at TIMESTAMPTZ)`)
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache/database: 建表失败")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	// 过期比较用参数绑定（time.Now），跨方言一致——SQLite 无 now() 函数
	rows, err := s.db.QueryRaw(ctx, `SELECT value FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`, key, time.Now().UTC())
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "cache/database: 读取失败")
	}
	if len(rows) == 0 {
		return nil, errs.ErrMiss
	}
	if raw, ok := rows[0]["value"].([]byte); ok {
		return raw, nil
	}
	if str, ok := rows[0]["value"].(string); ok {
		return []byte(str), nil
	}
	return nil, errs.NewError("internal_error", "cache/database: 值类型异常")
}

func (s *Store) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if ttl != cache.Forever && ttl <= 0 {
		return errs.NewError("invalid_argument", "cache/database: TTL 必须显式为正数或 cache.Forever")
	}
	if ttl == cache.Forever {
		if _, err := s.db.Raw(ctx, `INSERT INTO "rise_cache" (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = $2, expires_at = NULL`, key, val); err != nil {
			return errs.Wrap(err, "internal_error", "cache/database: 写入失败")
		}
		return nil
	}
	exp := time.Now().UTC().Add(ttl)
	_, err := s.db.Raw(ctx, `INSERT INTO "rise_cache" (key, value, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET value = $2, expires_at = $3`, key, val, exp)
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache/database: 写入失败")
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.db.Raw(ctx, `DELETE FROM "rise_cache" WHERE key = $1`, key)
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache/database: 删除失败")
	}
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	rows, err := s.db.QueryRaw(ctx, `SELECT 1 FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`, key, time.Now().UTC())
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache/database: Exists 失败")
	}
	return len(rows) > 0, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	// 语义（三驱动统一，Q3）：保留既有 TTL；键不存在或已过期 → 从 0 起算，
	// 新键无 TTL（对齐 Redis INCRBY）。单语句原子递增按方言（ADR-012）。
	// MySQL 不支持（Q3 起显式报错——原两步非原子分支口径与包文档矛盾）。
	var rows []map[string]any
	var err error
	now := time.Now().UTC()
	switch s.db.Dialect() {
	case database.DialectMySQL:
		return 0, errs.NewError("invalid_argument", "cache/database: MySQL 方言不支持（仅 PG/SQLite，见包文档）")
	case database.DialectSQLite:
		rows, err = s.db.QueryRaw(ctx, `INSERT INTO `+s.q("rise_cache")+` (key, value, expires_at) VALUES ($1, $2, NULL)
ON CONFLICT(key) DO UPDATE SET
  value = CASE
    WHEN `+s.q("rise_cache")+`.expires_at IS NOT NULL AND `+s.q("rise_cache")+`.expires_at <= $4 THEN $2
    ELSE CAST(CAST(`+s.q("rise_cache")+`.value AS INTEGER) + $3 AS TEXT) END,
  expires_at = CASE
    WHEN `+s.q("rise_cache")+`.expires_at IS NOT NULL AND `+s.q("rise_cache")+`.expires_at <= $4 THEN NULL
    ELSE `+s.q("rise_cache")+`.expires_at END
RETURNING CAST(`+s.q("rise_cache")+`.value AS INTEGER)`,
			key, strconv.FormatInt(delta, 10), delta, now)
	default: // PG：bytea ↔ 十进制文本转换走 convert_from/convert_to（原 ::text 取到 \x 转义串）
		rows, err = s.db.QueryRaw(ctx, `INSERT INTO "rise_cache" (key, value, expires_at) VALUES ($1, $2, NULL)
ON CONFLICT (key) DO UPDATE SET
  value = CASE
    WHEN "rise_cache".expires_at IS NOT NULL AND "rise_cache".expires_at <= $4 THEN $2
    ELSE convert_to((convert_from("rise_cache".value, 'UTF8')::bigint + $3)::text, 'UTF8') END,
  expires_at = CASE
    WHEN "rise_cache".expires_at IS NOT NULL AND "rise_cache".expires_at <= $4 THEN NULL
    ELSE "rise_cache".expires_at END
RETURNING convert_from("rise_cache".value, 'UTF8')::bigint`,
			key, []byte(strconv.FormatInt(delta, 10)), delta, now)
	}
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "cache/database: Incr 失败")
	}
	if len(rows) == 0 {
		return 0, errs.NewError("internal_error", "cache/database: Incr 返回空")
	}
	for _, v := range rows[0] {
		switch x := v.(type) {
		case int64:
			return x, nil
		case float64:
			return int64(x), nil
		case string:
			if n, err := strconv.ParseInt(x, 10, 64); err == nil {
				return n, nil
			}
		case []byte:
			if n, err := strconv.ParseInt(string(x), 10, 64); err == nil {
				return n, nil
			}
		}
	}
	return 0, errs.NewError("internal_error", "cache/database: Incr 结果无法解析")
}

func (s *Store) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	// 过期比较参数绑定（跨方言一致——SQLite 无 now()）
	if ttl == cache.Forever {
		// Forever → 清除过期 = 永久（三驱动统一语义；原实现把 -1 当负
		// 时长计算 expires_at = now-1ns，键立即失效，Q3 修复）
		n, err := s.db.Raw(ctx, `UPDATE "rise_cache" SET expires_at = NULL WHERE key = $1
AND (expires_at IS NULL OR expires_at > $2)`,
			key, time.Now().UTC())
		if err != nil {
			return false, errs.Wrap(err, "internal_error", "cache/database: Expire 失败")
		}
		return n > 0, nil
	}
	if ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache/database: TTL 非法")
	}
	n, err := s.db.Raw(ctx, `UPDATE "rise_cache" SET expires_at = $1 WHERE key = $2
AND (expires_at IS NULL OR expires_at > $3)`,
		time.Now().UTC().Add(ttl), key, time.Now().UTC())
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache/database: Expire 失败")
	}
	return n > 0, nil
}

// ---- LockStore（Q3）：复用 rise_cache 表，锁键 lock: 前缀 ----

// AcquireLock 清理过期占位后 INSERT ON CONFLICT DO NOTHING（RowsAffected 判定）。
func (s *Store) AcquireLock(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	if ttl <= 0 {
		return "", false, errs.NewError("invalid_argument", "cache/database: 锁 TTL 必须为正数")
	}
	lockKey := "lock:" + key
	if _, err := s.db.Raw(ctx, `DELETE FROM "rise_cache" WHERE key = $1
AND expires_at IS NOT NULL AND expires_at <= $2`, lockKey, time.Now().UTC()); err != nil {
		return "", false, errs.Wrap(err, "internal_error", "cache/database: 加锁失败")
	}
	token := newToken()
	n, err := s.db.Raw(ctx, `INSERT INTO "rise_cache" (key, value, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (key) DO NOTHING`,
		lockKey, []byte(token), time.Now().UTC().Add(ttl))
	if err != nil {
		return "", false, errs.Wrap(err, "internal_error", "cache/database: 加锁失败")
	}
	if n == 0 {
		return "", false, nil // 已被其他实例持有
	}
	return token, true, nil
}

// ReleaseLock 按 token 删除；0 行 → conflict（与 memory/redis 驱动语义一致）。
func (s *Store) ReleaseLock(ctx context.Context, key, token string) error {
	n, err := s.db.Raw(ctx, `DELETE FROM "rise_cache" WHERE key = $1 AND value = $2`,
		"lock:"+key, []byte(token))
	if err != nil {
		return errs.Wrap(err, "internal_error", "cache/database: 释放锁失败")
	}
	if n == 0 {
		return errs.NewError("conflict", "cache: 锁已被他人持有或已过期")
	}
	return nil
}

// ExtendLock 校验 token 后重置过期时间（Q4，LockExtender）。
func (s *Store) ExtendLock(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache/database: 锁 TTL 必须为正数")
	}
	n, err := s.db.Raw(ctx, `UPDATE "rise_cache" SET expires_at = $1 WHERE key = $2 AND value = $3
AND (expires_at IS NULL OR expires_at > $4)`,
		time.Now().UTC().Add(ttl), "lock:"+key, []byte(token), time.Now().UTC())
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache/database: 续期失败")
	}
	return n > 0, nil
}

func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
