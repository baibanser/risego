// Package database 实现 cache.Store 的 PostgreSQL/SQLite 驱动（v1.1.x）。
// 表 rise_cache（幂等建表）；过期惰性删除。
package database

import (
	"context"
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
	rows, err := s.db.QueryRaw(ctx, `SELECT value FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > now())`, key)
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
		_, err := s.db.Raw(ctx, `INSERT INTO "rise_cache" (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = $2, expires_at = NULL`, key, val)
		return errs.Wrap(err, "internal_error", "cache/database: 写入失败")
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
	return errs.Wrap(err, "internal_error", "cache/database: 删除失败")
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	rows, err := s.db.QueryRaw(ctx, `SELECT 1 FROM "rise_cache" WHERE key = $1
AND (expires_at IS NULL OR expires_at > now())`, key)
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache/database: Exists 失败")
	}
	return len(rows) > 0, nil
}

func (s *Store) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	// Upsert + RETURNING：原子递增（value 存 TEXT，转 bigint 运算后回写）
	rows, err := s.db.QueryRaw(ctx, `INSERT INTO "rise_cache" (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = ("rise_cache".value::text::bigint + $3)::text
RETURNING ("rise_cache".value::text::bigint)`, key, strconv.FormatInt(delta, 10), delta)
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
	if ttl != cache.Forever && ttl <= 0 {
		return false, errs.NewError("invalid_argument", "cache/database: TTL 非法")
	}
	n, err := s.db.Raw(ctx, `UPDATE "rise_cache" SET expires_at = $1 WHERE key = $2
AND (expires_at IS NULL OR expires_at > now())`,
		time.Now().UTC().Add(ttl), key)
	if err != nil {
		return false, errs.Wrap(err, "internal_error", "cache/database: Expire 失败")
	}
	return n > 0, nil
}

// strings 未使用占位（保持 import 对齐）
