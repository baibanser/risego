// Package database 是 RiseGo 数据层（D07：PostgreSQL 首发，pgx/v5）。
// 分层规则：只依赖 errs，MUST NOT 依赖根包 risego（文档 02 §2.2）。
package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options 连接池参数（默认值见文档 04 §9）。
type Options struct {
	DSN             string
	MaxConns        int32         // 默认 20
	MinConns        int32         // 默认 2
	ConnMaxLifetime time.Duration // 默认 30m
}

// querier 是 DB 与 Tx 共同的最小查询能力。
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Executor 可执行 SQL 的对象：*DB 与 *Tx 均实现（总纲 P2/D10）。
type Executor interface {
	Table(name string) *QueryBuilder
}

// DB 是连接池句柄。App 持有它仅供框架内部使用（文档 02 §4.2），
// 业务依赖经 bootstrap 注入。
type DB struct {
	pool *pgxpool.Pool
}

// Open 建立连接池。启动期失败直接返回错误（运行期不静默重试）。
func Open(ctx context.Context, opts Options) (*pgxpool.Pool, error) {
	if opts.DSN == "" {
		return nil, errs.NewError("internal_error", "database: DSN 不能为空")
	}
	cfg, err := pgxpool.ParseConfig(opts.DSN)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "database: DSN 解析失败")
	}
	if opts.MaxConns > 0 {
		cfg.MaxConns = opts.MaxConns
	}
	if opts.MinConns > 0 {
		cfg.MinConns = opts.MinConns
	}
	if opts.ConnMaxLifetime > 0 {
		cfg.MaxConnLifetime = opts.ConnMaxLifetime
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "database: 连接池创建失败")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errs.Wrap(err, "internal_error", "database: 连接失败")
	}
	return pool, nil
}

// New 用已有连接池构造 DB。
func New(pool *pgxpool.Pool) *DB { return &DB{pool: pool} }

func (db *DB) Table(name string) *QueryBuilder {
	return newQueriedBuilder(db.pool, name)
}

// Close 关闭连接池。
func (db *DB) Close() { db.pool.Close() }

// Ping 健康检查用。
func (db *DB) Ping(ctx context.Context) error { return db.pool.Ping(ctx) }

// Transaction 执行事务闭包（D10：tx 显式传参）。
// 闭包返回 error → 回滚；panic → 回滚后重抛；提交失败返回给调用者。
func (db *DB) Transaction(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return errs.Wrap(err, "internal_error", "database: 开启事务失败")
	}
	t := &Tx{q: tx}
	if err := t.run(ctx, fn); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return errs.Wrap(err, "internal_error", "database: 提交事务失败")
	}
	return nil
}

// Tx 事务句柄。闭包内所有操作 MUST 使用 tx（文档 04 §7）。
type Tx struct {
	q  querier
	pt pgx.Tx // 供 SAVEPOINT 嵌套（M3）
}

func (tx *Tx) Table(name string) *QueryBuilder { return newQueriedBuilder(tx.q, name) }

func (tx *Tx) run(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = tx.q.Exec(context.WithoutCancel(ctx), "ROLLBACK")
			panic(r)
		}
	}()
	if err := fn(ctx, tx); err != nil {
		_, _ = tx.q.Exec(context.WithoutCancel(ctx), "ROLLBACK")
		return err
	}
	return nil
}

// WithRetry 序列化冲突（40001）重试，仅用于幂等操作（M3 补退避策略）。
func (db *DB) WithRetry(ctx context.Context, attempts int, fn func(ctx context.Context) error) error {
	var last error
	for i := 0; i < attempts; i++ {
		last = fn(ctx)
		if last == nil {
			return nil
		}
		if !isSerializationFailure(last) {
			return last
		}
	}
	return last
}

func isSerializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01"
	}
	return false
}

func errNoExecutor() error {
	return errs.NewError("internal_error", "database: QueryBuilder 未绑定 Executor（请经 db.Table/tx.Table 创建）")
}

func errIdentifier(v string) error {
	return errs.NewError("invalid_argument", fmt.Sprintf("database: 非法标识符 %q", v))
}
