// Package database 实现 session.Store 的 PostgreSQL 驱动（v1.1.x）。
// 表 rise_sessions（幂等建表）；JSON 序列化与 Redis/Memory 驱动语义一致。
// 过期判定由 session.Load 双超时完成（惰性销毁）；物理记录清理经 Purge
// （Q11）显式触发，或经 RegisterPurge 一行挂到 schedule.Runner（每分钟
// 执行，多实例互斥由 Runner 的 LockStore 保证）。
package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/session"
)

// Store session PostgreSQL 驱动。
// ttl 为 Purge 的默认空闲阈值（Q11 起生效）；会话本身的双超时判定仍由
// session.Config（IdleTimeout/AbsoluteTimeout）驱动，与本字段无关。
type Store struct {
	db  *database.DB
	ttl time.Duration
}

// New 构造 session database 驱动。
func New(db *database.DB, ttl time.Duration) *Store {
	return &Store{db: db, ttl: ttl}
}

const sessionsTable = "rise_sessions"

func execCount(ctx context.Context, db *database.DB, sqlStr string, args ...any) (int64, error) {
	tag, err := db.ExecObserved(ctx, sessionsTable, sqlStr, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Ensure 建表（幂等）。
func (s *Store) Ensure(ctx context.Context) error {
	_, err := s.db.ExecObserved(ctx, sessionsTable, `CREATE TABLE IF NOT EXISTS "rise_sessions" (
  id VARCHAR(128) PRIMARY KEY,
  data TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL,
  last_seen TIMESTAMPTZ NOT NULL,
  version BIGINT NOT NULL DEFAULT 0)`)
	if err != nil {
		return wrapKeep(err, "session/database: 建表失败")
	}
	if _, err := s.db.ExecObserved(ctx, sessionsTable, `ALTER TABLE "rise_sessions"
  ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 0`); err != nil {
		return wrapKeep(err, "session/database: 版本列迁移失败")
	}
	return nil
}

func conflictErr() error {
	return errs.NewError("conflict", "session/database: 并发更新冲突（版本已变化）", errs.WithStatus(409))
}

func (s *Store) Load(ctx context.Context, id string) (*session.Data, bool, error) {
	d, _, ok, err := s.LoadVersion(ctx, id)
	return d, ok, err
}

// LoadVersion 实现 session.VersionedStore。
func (s *Store) LoadVersion(ctx context.Context, id string) (*session.Data, int64, bool, error) {
	rows, err := s.db.QueryObserved(ctx, sessionsTable, `SELECT data, version FROM "rise_sessions" WHERE id = $1`, id)
	if err != nil {
		return nil, 0, false, wrapKeep(err, "session/database: 读取失败")
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, 0, false, wrapKeep(err, "session/database: 读取失败")
		}
		return nil, 0, false, nil
	}
	var raw string
	var ver int64
	if err := rows.Scan(&raw, &ver); err != nil {
		return nil, 0, false, wrapKeep(err, "session/database: 读取失败")
	}
	var d session.Data
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, 0, false, wrapKeep(err, "session/database: 数据损坏")
	}
	return &d, ver, true, nil
}

func toInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case []byte:
		n, err := strconv.ParseInt(string(x), 10, 64)
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func (s *Store) Save(ctx context.Context, id string, d *session.Data) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return wrapKeep(err, "session/database: 序列化失败")
	}
	// UPSERT（兼容旧 Save 的无条件语义；版本号递增供后续 CAS 使用）
	_, err = execCount(ctx, s.db, `INSERT INTO "rise_sessions" (id, data, created_at, last_seen, version)
VALUES ($1, $2, $3, $4, 0)
ON CONFLICT (id) DO UPDATE SET data = $2, last_seen = $4, version = "rise_sessions"."version" + 1`,
		id, string(raw), d.CreatedAt, d.LastSeen)
	if err != nil {
		return wrapKeep(err, "session/database: 写入失败")
	}
	return nil
}

// SaveVersion 实现 session.VersionedStore 的 CAS 写入（ON CONFLICT 语法）。
func (s *Store) SaveVersion(ctx context.Context, id string, d *session.Data, expectedVersion int64) (int64, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return 0, wrapKeep(err, "session/database: 序列化失败")
	}
	if expectedVersion == 0 {
		n, err := execCount(ctx, s.db, `INSERT INTO "rise_sessions" (id, data, created_at, last_seen, version)
VALUES ($1, $2, $3, $4, 1)
ON CONFLICT (id) DO NOTHING`,
			id, string(raw), d.CreatedAt, d.LastSeen)
		if err != nil {
			return 0, wrapKeep(err, "session/database: 写入失败")
		}
		if n == 1 {
			return 1, nil
		}
		n, err = execCount(ctx, s.db, `UPDATE "rise_sessions"
SET data = $2, last_seen = $3, version = version + 1
WHERE id = $1 AND version = 0`,
			id, string(raw), d.LastSeen)
		if err != nil {
			return 0, wrapKeep(err, "session/database: 写入失败")
		}
		if n == 0 {
			return 0, conflictErr()
		}
		return 1, nil
	}
	n, err := execCount(ctx, s.db, `UPDATE "rise_sessions"
SET data = $2, last_seen = $4, version = version + 1
WHERE id = $1 AND version = $3`,
		id, string(raw), expectedVersion, d.LastSeen)
	if err != nil {
		return 0, wrapKeep(err, "session/database: 写入失败")
	}
	if n == 0 {
		return 0, conflictErr()
	}
	return expectedVersion + 1, nil
}

func (s *Store) Destroy(ctx context.Context, id string) error {
	_, err := execCount(ctx, s.db, `DELETE FROM "rise_sessions" WHERE id = $1`, id)
	if err != nil {
		return wrapKeep(err, "session/database: 删除失败")
	}
	return nil
}

// PurgeScheduler 周期任务注册器的最小接口（Q11）：*schedule.Runner 天然满足。
// 定义在本地而非直接 import schedule，保持 session 不反向依赖上层调度包。
type PurgeScheduler interface {
	EveryMinute(name string, fn func(ctx context.Context) error) error
}

// RegisterPurge 把过期清理注册为每分钟任务（Q11 开箱接线）：
//
//	store := sessiondatabase.New(db, time.Hour)
//	store.RegisterPurge(runner, time.Hour, 24*time.Hour)
//
// idle/absolute 语义同 Purge；均为 0 时回落到构造 ttl。多实例部署时
// Runner.WithLocker 负责同一时刻单执行者。
func (s *Store) RegisterPurge(r PurgeScheduler, idle, absolute time.Duration) error {
	if r == nil {
		return errs.NewError("invalid_argument", "session/database: RegisterPurge 需要任务注册器")
	}
	if idle <= 0 && absolute <= 0 && s.ttl <= 0 {
		return errs.NewError("invalid_argument",
			"session/database: RegisterPurge 需要显式 idle/absolute 超时，或构造时传入 ttl > 0")
	}
	return r.EveryMinute("session:purge", func(ctx context.Context) error {
		_, err := s.Purge(ctx, idle, absolute)
		return err
	})
}

// purgeBatch 批量删除行数（避免一次性大事务，Q11）。
const purgeBatch = 500

// Purge 清理过期会话记录（Q11）：删除 last_seen 早于 now-idle 或
// created_at 早于 now-absolute 的行；超时为 0 表示该条件不参与。
// idle==0 && absolute==0 时以构造参数 ttl 作为 idle 阈值（ttl<=0 且无
// 显式阈值 → invalid_argument）。内部按 purgeBatch 行批次循环（LIMIT 子查询），
// 直到删空或 ctx 取消，返回删除总数。
func (s *Store) Purge(ctx context.Context, idle, absolute time.Duration) (int64, error) {
	if idle == 0 && absolute == 0 {
		if s.ttl <= 0 {
			return 0, errs.NewError("invalid_argument",
				"session/database: Purge 需要显式 idle/absolute 超时，或构造时传入 ttl > 0")
		}
		idle = s.ttl
	}
	now := time.Now().UTC()
	var conds []string
	var args []any
	if idle > 0 {
		conds = append(conds, fmt.Sprintf("last_seen < $%d", len(args)+1))
		args = append(args, now.Add(-idle))
	}
	if absolute > 0 {
		conds = append(conds, fmt.Sprintf("created_at < $%d", len(args)+1))
		args = append(args, now.Add(-absolute))
	}
	if len(conds) == 0 {
		return 0, errs.NewError("invalid_argument", "session/database: Purge 无可用清理条件")
	}
	args = append(args, int64(purgeBatch))
	limitIdx := len(args)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, nil // 取消时返回已删数量
		}
		n, err := execCount(ctx, s.db, `DELETE FROM "rise_sessions" WHERE id IN (
  SELECT id FROM "rise_sessions" WHERE `+strings.Join(conds, " OR ")+`
  LIMIT $`+fmt.Sprint(limitIdx)+`)`,
			args...)
		if err != nil {
			return total, wrapKeep(err, "session/database: Purge 失败")
		}
		total += n
		if n < purgeBatch {
			return total, nil
		}
	}
}
