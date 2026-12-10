// Package redis 是会话的 Redis 驱动（生产默认，总纲 §6.4）。
package redis

import (
	"context"
	"encoding/json"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/session"
	goredis "github.com/redis/go-redis/v9"
)

// Store Redis 会话驱动。
type Store struct {
	client *goredis.Client
	prefix string
	ttl    time.Duration // 键 TTL（绝对超时上限，由 middleware 配置传入）
}

// New 构造 Redis 驱动。
func New(client *goredis.Client, ttl time.Duration) *Store {
	return &Store{client: client, prefix: "risego:sess:", ttl: ttl}
}

func (s *Store) key(id string) string { return s.prefix + id }

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	raw, err := s.client.Get(ctx, s.key(id)).Bytes()
	if err != nil {
		if err == goredis.Nil {
			return nil, false, nil
		}
		return nil, false, errs.Wrap(err, "internal_error", "session: Redis 读取失败")
	}
	var d session.Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, false, errs.Wrap(err, "internal_error", "session: 数据损坏")
	}
	return &d, true, nil
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return errs.Wrap(err, "internal_error", "session: 序列化失败")
	}
	ttl := s.ttl
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if err := s.client.Set(ctx, s.key(id), raw, ttl).Err(); err != nil {
		return errs.Wrap(err, "internal_error", "session: Redis 写入失败")
	}
	return nil
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, s.key(id)).Err(); err != nil && err != goredis.Nil {
		return errs.Wrap(err, "internal_error", "session: Redis 删除失败")
	}
	return nil
}
