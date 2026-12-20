// Package redis 是会话的 Redis 驱动（生产默认，总纲 §6.4）。
package redis

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
	goredis "github.com/redis/go-redis/v9"
)

const saveVersionLua = `
local dataKey = KEYS[1]
local verKey = KEYS[2]
local cur = tonumber(redis.call('get', verKey) or '0') or 0
local expected = tonumber(ARGV[2])
if expected >= 0 then
  local exists = redis.call('exists', dataKey)
  if exists == 1 then
    if cur ~= expected then return 0 end
  else
    if expected ~= 0 then return 0 end
    cur = 0
  end
end
local nv = cur + 1
redis.call('set', dataKey, ARGV[1], 'PX', ARGV[3])
redis.call('set', verKey, nv, 'PX', ARGV[3])
return nv
`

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

func (s *Store) key(id string) string    { return s.prefix + id }
func (s *Store) verKey(id string) string { return s.prefix + id + ":ver" }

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

// loadVersionLua 原子读取 data+version（v1.7.4 P-07：单往返，避免两读交错丢更新）。
const loadVersionLua = `
local data = redis.call('get', KEYS[1])
if not data then return {} end
local ver = redis.call('get', KEYS[2])
if not ver then ver = '0' end
return {data, ver}
`

// LoadVersion 实现 session.VersionedStore；旧数据无版本键视为 0。
func (s *Store) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	res, err := s.client.Eval(ctx, loadVersionLua, []string{s.key(id), s.verKey(id)}).Result()
	if err != nil {
		return nil, 0, false, errs.Wrap(err, "internal_error", "session: Redis 读取失败")
	}
	arr, ok := res.([]interface{})
	if !ok || len(arr) == 0 {
		return nil, 0, false, nil
	}
	raw, _ := arr[0].(string)
	var d session.Data
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, 0, false, errs.Wrap(err, "internal_error", "session: 数据损坏")
	}
	var ver int64
	if len(arr) > 1 {
		switch v := arr[1].(type) {
		case string:
			ver, _ = strconv.ParseInt(v, 10, 64)
		case int64:
			ver = v
		}
	}
	return &d, ver, true, nil
}

func (s *Store) saveRaw(ctx context.Context, id string, d *session.Data, expected int64) (int64, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "session: 序列化失败")
	}
	ttl := s.ttl
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	ms := ttl.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	nv, err := s.client.Eval(ctx, saveVersionLua,
		[]string{s.key(id), s.verKey(id)},
		string(raw), strconv.FormatInt(expected, 10), strconv.FormatInt(ms, 10)).Int64()
	if err != nil {
		return 0, errs.Wrap(err, "internal_error", "session: Redis 写入失败")
	}
	if expected >= 0 && nv == 0 {
		return 0, errs.NewError("conflict", "session: 并发更新冲突（版本已变化）", errs.WithStatus(409))
	}
	return nv, nil
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	_, err := s.saveRaw(ctx, id, d, -1)
	return err
}

// SaveVersion 实现 session.VersionedStore 的 Lua 原子 CAS 写入。
func (s *Store) SaveVersion(ctx context.Context, id string, d *session.Data, expectedVersion int64) (int64, error) {
	return s.saveRaw(ctx, id, d, expectedVersion)
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, s.key(id), s.verKey(id)).Err(); err != nil && err != goredis.Nil {
		return errs.Wrap(err, "internal_error", "session: Redis 删除失败")
	}
	return nil
}
