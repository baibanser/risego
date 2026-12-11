// Package database 实现 session.Store 的 PostgreSQL/SQLite 驱动（v1.1.x）。
// 表 rise_sessions（幂等建表）；JSON 序列化与 Redis/Memory 驱动语义一致。
package database

import (
	"context"
	"encoding/json"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
)

// Store session PostgreSQL/SQLite 驱动。
type Store struct {
	db  *database.DB
	ttl time.Duration
}

// New 构造 session database 驱动。
func New(db *database.DB, ttl time.Duration) *Store {
	return &Store{db: db, ttl: ttl}
}

// Ensure 建表（幂等）。
func (s *Store) Ensure(ctx context.Context) error {
	_, err := s.db.Raw(ctx, `CREATE TABLE IF NOT EXISTS "rise_sessions" (
  id VARCHAR(128) PRIMARY KEY,
  data TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  last_seen TIMESTAMPTZ NOT NULL)`)
	if err != nil {
		return errs.Wrap(err, "internal_error", "session/database: 建表失败")
	}
	return nil
}

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	rows, err := s.db.QueryRaw(ctx, `SELECT data FROM "rise_sessions" WHERE id = $1`, id)
	if err != nil {
		return nil, false, errs.Wrap(err, "internal_error", "session/database: 读取失败")
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	raw, _ := rows[0]["data"].(string)
	var d session.Data
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, false, errs.Wrap(err, "internal_error", "session/database: 数据损坏")
	}
	return &d, true, nil
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return errs.Wrap(err, "internal_error", "session/database: 序列化失败")
	}
	// 注：过期由 session.Load 按 LastSeen/双超时判定（v1.3.3 移除 Save 中
	// 从未使用的 ttl 本地计算——ineffassign）。
	// UPSERT
	_, err = s.db.Raw(ctx, `INSERT INTO "rise_sessions" (id, data, created_at, last_seen)
VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE SET data = $2, last_seen = $4`,
		id, string(raw), d.CreatedAt, d.LastSeen)
	if err != nil {
		return errs.Wrap(err, "internal_error", "session/database: 写入失败")
	}
	return nil
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	_, err := s.db.Raw(ctx, `DELETE FROM "rise_sessions" WHERE id = $1`, id)
	if err != nil {
		return errs.Wrap(err, "internal_error", "session/database: 删除失败")
	}
	return nil
}
