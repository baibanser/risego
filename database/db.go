// Package database 是 RiseGo 数据层（D07：PostgreSQL 首发，pgx/v5）。
// 分层规则：只依赖 errs，MUST NOT 依赖根包 risego（文档 02 §2.2）。
package database

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options 连接池参数（默认值见文档 04 §9）。
type Options struct {
	DSN                 string
	MaxConns            int32         // 默认 20
	MinConns            int32         // 默认 2（显式 MaxConns 更小时收敛到不超过 MaxConns）
	ConnMaxLifetime     time.Duration // 默认 30m
	ConnectRetries      int           // 启动期 Ping 失败后的重试次数；默认 0（不重试，保持快速失败）
	ConnectRetryBackoff time.Duration // 首次启动重试等待（默认 100ms，指数增长封顶 2s）
	// AfterConnect 连接建立回调（v1.1.2）：注册 pgx codec 等。
	// 第三方依赖隔离：如 decimal codec 经 database/decimal.Register 注入，核心包不引依赖。
	AfterConnect func(ctx context.Context, conn *pgx.Conn) error
}

// Dialect SQL 方言（ADR-012，v1.2.0）：影响占位符（$n vs ?）、标识符引号
// （" vs backtick）、schema 类型映射、migrate 锁语句。
type Dialect int

const (
	DialectPostgres Dialect = iota // 默认（零值 = 现状行为）
	DialectMySQL
	DialectSQLite
)

// ObservedExecutor 可选观测执行入口（v1.7.5，ADR-030）：ORM 等上层经此调用
// 统一纳入 DB 指标与慢 SQL 日志（QueryBuilder 之外的执行路径）。
type ObservedExecutor interface {
	QueryObserved(ctx context.Context, table, sqlStr string, args ...any) (Rows, error)
	ExecObserved(ctx context.Context, table, sqlStr string, args ...any) (Result, error)
}

// ObservedIDInsertExecer 可选带观测的 INSERT 回填主键入口（v1.7.5，ADR-030）：
// ORM 在 MySQL/SQLite 等无 RETURNING 方言的 Create 路径经此纳入指标与慢 SQL 日志。
type ObservedIDInsertExecer interface {
	ExecReturningIDObserved(ctx context.Context, table, sqlStr string, args ...any) (string, error)
}

// ExecReturningIDObserved 带指标/慢日志的 INSERT 主键回填（v1.7.5）。
func (db *DB) ExecReturningIDObserved(ctx context.Context, table, sqlStr string, args ...any) (string, error) {
	CheckGuard(ctx, db)
	start := time.Now()
	id, err := db.ExecReturningID(ctx, sqlStr, args...)
	observeDB(db.metrics, db.logger, db.slowQueryThreshold, table, sqlStr, time.Since(start))
	return id, err
}

// PoolStats 返回连接池使用情况（used/inUse, idle, max）；不支持的后端返回零值。
func (db *DB) PoolStats() (used, idle, max int) {
	if db.pool != nil {
		st := db.pool.Stat()
		return int(st.AcquiredConns()), int(st.IdleConns()), int(st.MaxConns())
	}
	if ps, ok := db.q.(interface{ PoolStats() (int, int, int) }); ok {
		return ps.PoolStats()
	}
	return 0, 0, 0
}

// QueryObserved 带指标/慢日志的原始查询（v1.7.5）。
func (db *DB) QueryObserved(ctx context.Context, table, sqlStr string, args ...any) (Rows, error) {
	CheckGuard(ctx, db)
	start := time.Now()
	r, err := db.query(ctx, sqlStr, args...)
	observeDB(db.metrics, db.logger, db.slowQueryThreshold, table, sqlStr, time.Since(start))
	return r, err
}

// ExecObserved 带指标/慢日志的原始执行（v1.7.5）。
func (db *DB) ExecObserved(ctx context.Context, table, sqlStr string, args ...any) (Result, error) {
	CheckGuard(ctx, db)
	start := time.Now()
	tag, err := db.execRaw(ctx, sqlStr, args...)
	observeDB(db.metrics, db.logger, db.slowQueryThreshold, table, sqlStr, time.Since(start))
	return tag, err
}

// Dialecter 可选接口：非 pgx 后端（adapters）声明方言。
// QueryBuilder/orm/migrate 从 exec 断言获取；缺省 DialectPostgres（PG 路径零改动）。
type Dialecter interface {
	Dialect() Dialect
}

// IDInsertExecer 可选接口（ADR-012 §4）：由 database/sql 驱动适配器实现——
// INSERT 后经 Result.LastInsertId() 取回自增主键（同连接内由 driver 返回）。
// 返回值统一字符串（调用方按模型主键类型转换）。
type IDInsertExecer interface {
	ExecReturningID(ctx context.Context, sql string, args ...any) (string, error)
}

// SingleConnLocker 可选接口（ADR-012 §6）：非 PG 后端的迁移互斥锁——
// 由适配器在专用连接上持锁执行 fn（连接归还前释放）。SQLite 单写者 no-op。
type SingleConnLocker interface {
	WithLock(ctx context.Context, name string, fn func() error) error
}

// SQLTx 非 pgx 后端的事务句柄（ADR-014 §1；v1.7.1 起返回 Rows/Result）。
// Query/Exec 形态与 QueryExecer 一致（不再暴露 pgx.Rows/CommandTag）。
type SQLTx interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
	Commit() error
	Rollback() error
}

// TxStarter 可选接口（ADR-014 §2）：非 pgx 后端开启事务。
// isoLevel 为 IsolationLevel 字符串（如 "READ COMMITTED"）；空串 = 后端默认。
// MySQL 映射 sql.Level*；SQLite 忽略隔离级别。
type TxStarter interface {
	BeginSQL(ctx context.Context, isoLevel string) (SQLTx, error)
}

// querier 是 DB 与 Tx 共同的最小查询能力。
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
}

// Executor 可执行 SQL 的对象：*DB 与 *Tx 均实现（总纲 P2/D10）。
// Query/Exec 供 orm 等上层直接执行（MUST 参数化）；v1.7.1（ADR-026）起返回 Rows/Result，
// 不再在公开签名中暴露 pgx。/Tx 实现。
type Executor interface {
	Table(name string) *QueryBuilder
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
}

// MetricsHook 数据库指标钩子（metrics.Metrics 实现；总纲 §11.2）。
type MetricsHook interface {
	ObserveDBQuery(table, op string, d time.Duration)
}

// DB 是连接池句柄。App 持有它仅供框架内部使用（文档 02 §4.2），
// 业务依赖经 bootstrap 注入。
// pool 为 pgx 后端连接池（PG）；q 为非 pgx 后端（如 SQLite）的查询器。
// Table/Query/Exec 经 q 优先路由（非 nil 时），否则走 pool。
type DB struct {
	pool               *pgxpool.Pool
	q                  querier // 非 pgx 后端（SQLite 等）；Table/Query/Exec 优先走此
	dialect            Dialect // ADR-012：从 q/pool 的 Dialecter 断言获取，默认 PG
	logger             *slog.Logger
	guard              bool
	metrics            MetricsHook
	slowQueryThreshold time.Duration
	queryTimeout       time.Duration // 显式查询超时（WithQueryTimeout；0 = 不强制）

	onCommitExec *onCommitExecutor // 可选有界 OnCommit 执行器（ADR-025）
}

// DBOption DB 构造选项。
type DBOption func(*DB)

// WithDebugTxGuard 开启事务内误用 db 检测（Debug 构建/开发环境启用）：
// 事务闭包内经 db 发起的查询（读/写）将 panic，提示改用 tx。
func WithDebugTxGuard() DBOption { return func(d *DB) { d.guard = true } }

// WithLogger DB 日志（嵌套事务过深告警、慢 SQL 告警等）。
func WithLogger(l *slog.Logger) DBOption { return func(d *DB) { d.logger = l } }

// WithSlowQueryThreshold 慢查询告警阈值（v1.7.4 P-05）；d<=0 使用默认 200ms。
func WithSlowQueryThreshold(d time.Duration) DBOption {
	return func(db *DB) { db.slowQueryThreshold = d }
}

// WithMetrics 挂接查询指标（risego_db_query_duration_seconds 等）。
func WithMetrics(h MetricsHook) DBOption { return func(d *DB) { d.metrics = h } }

// WithQueryTimeout 为经 DB/Tx/QueryBuilder 执行的查询与语句设置默认超时；
// d <= 0 表示不强制（默认），调用方 ctx 仍可设置更短超时。超时通过派生 ctx 生效，
// Rows 在 Close 时释放派生 ctx，不修改调用方原 ctx。
func WithQueryTimeout(d time.Duration) DBOption {
	return func(db *DB) { db.queryTimeout = d }
}

// QueryExecer 是非 pgx 后端（SQLite/MySQL 等）需实现的最小接口（ADR-010/026）。
// 驱动直接实现 database.Rows/Result，不再模拟 pgx 类型。
type QueryExecer interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (Result, error)
}

// NewFromQueryExecer 从非 pgx 后端构造 DB（ADR-010：SQLite 等测试驱动）。
// Ping/Pool/Acquire 不可用（仅 Table/Query/Exec/Raw 路径可用）。
// 方言经 q 的 Dialecter 断言获取（adapters 实现），缺省 PG。
func NewFromQueryExecer(q QueryExecer, opts ...DBOption) *DB {
	d := &DB{q: q, logger: slog.Default()}
	if dl, ok := q.(Dialecter); ok {
		d.dialect = dl.Dialect()
	}
	for _, f := range opts {
		f(d)
	}
	if d.onCommitExec == nil {
		d.onCommitExec = newOnCommitExecutor(OnCommitConfig{})
	}
	return d
}

// Dialect 返回方言（ADR-012：*DB 实现 Dialecter，orm/migrate 断言用）。
func (db *DB) Dialect() Dialect { return db.dialect }

// ExecReturningID 转发到后端适配器（ADR-012 §3：driver 同连接 LastInsertId）。
// 后端不支持时返回错误（PG 走 RETURNING 路径，不经此方法）。
func (db *DB) ExecReturningID(ctx context.Context, sql string, args ...any) (string, error) {
	if db.q == nil {
		return "", errNoExecutor()
	}
	return execReturningIDWithTimeout(ctx, db.queryTimeout, db.q, sql, args...)
}

// Lock 转发到后端适配器的单连接锁（ADR-012 §6：MySQL GET_LOCK/SQLite no-op）。
// PG 后端不支持（migrate 走 advisory lock 路径）。
func (db *DB) Lock(ctx context.Context, name string, fn func() error) error {
	if l, ok := db.q.(SingleConnLocker); ok {
		return l.WithLock(ctx, name, fn)
	}
	return errs.NewError("internal_error", "database: 当前后端不支持 Lock")
}

// buildPoolConfig 解析 DSN 并应用文档约定的连接池默认值（20/2/30m）。
// 显式参数优先；显式 MinConns 大于 MaxConns 返回错误；默认 MinConns 收敛到 MaxConns。
func buildPoolConfig(dsn string, opts Options) (*pgxpool.Config, error) {
	if dsn == "" {
		return nil, errs.NewError("internal_error", "database: DSN 不能为空")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "database: DSN 解析失败")
	}
	maxConns := opts.MaxConns
	if maxConns <= 0 {
		maxConns = 20
	}
	minConns := opts.MinConns
	if minConns <= 0 {
		minConns = 2
		if minConns > maxConns {
			minConns = maxConns
		}
	} else if minConns > maxConns {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("database: MinConns(%d) 不能大于 MaxConns(%d)", minConns, maxConns))
	}
	lifetime := opts.ConnMaxLifetime
	if lifetime <= 0 {
		lifetime = 30 * time.Minute
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = minConns
	cfg.MaxConnLifetime = lifetime
	// v1.1.2：AfterConnect 透传（codec 注册等；如 database/decimal.Register）
	if opts.AfterConnect != nil {
		userAfterConnect := opts.AfterConnect
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			return userAfterConnect(ctx, conn)
		}
	}
	return cfg, nil
}

// Open 建立连接池。启动期失败直接返回错误（默认不重试；ConnectRetries>0 时可显式开启退避重试）。
func Open(ctx context.Context, opts Options) (*pgxpool.Pool, error) {
	cfg, err := buildPoolConfig(opts.DSN, opts)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "database: 连接池创建失败")
	}
	backoff := opts.ConnectRetryBackoff
	if backoff <= 0 {
		backoff = 100 * time.Millisecond
	}
	if err := retryWithBackoff(ctx, opts.ConnectRetries, backoff, func() error {
		return pool.Ping(ctx)
	}); err != nil {
		pool.Close()
		return nil, errs.Wrap(err, "internal_error", "database: 连接失败")
	}
	return pool, nil
}

// retryWithBackoff 执行首次尝试并在失败时最多重试 retries 次；backoff 指数增长封顶 2s，尊重 ctx。
func retryWithBackoff(ctx context.Context, retries int, backoff time.Duration, fn func() error) error {
	if retries < 0 {
		retries = 0
	}
	if backoff <= 0 {
		backoff = 100 * time.Millisecond
	}
	err := fn()
	for attempt := 1; err != nil && attempt <= retries; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		wait := backoff
		for i := 1; i < attempt && wait < 2*time.Second; i++ {
			wait *= 2
		}
		if wait > 2*time.Second {
			wait = 2 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
		err = fn()
	}
	return err
}

// New 用已有连接池构造 DB。
func New(pool *pgxpool.Pool, opts ...DBOption) *DB {
	d := &DB{pool: pool, logger: slog.Default()}
	for _, f := range opts {
		f(d)
	}
	if d.onCommitExec == nil {
		d.onCommitExec = newOnCommitExecutor(OnCommitConfig{})
	}
	return d
}

func (db *DB) Table(name string) *QueryBuilder {
	q := db.querierOr()
	b := newQueriedBuilder(q, name)
	b.db = db
	b.metrics = db.metrics
	b.logger = db.logger
	b.queryTimeout = db.queryTimeout
	if db.slowQueryThreshold > 0 {
		b.slowThreshold = db.slowQueryThreshold
	}
	return b
}

// querierOr 返回可用查询器：q 非 nil → q；否则 pool（经 pgxSessionAdapter 适配）。
func (db *DB) querierOr() querier {
	if db.q != nil {
		return db.q
	}
	if db.pool == nil {
		return nil
	}
	return pgxSessionAdapter{s: db.pool}
}

// Close 关闭连接池。若配置了有界 OnCommit 执行器，先以 5s 宽限期等待回调排空
// （v1.7.1，ADR-026；超时仅记 warn 后继续关闭），保证回调可安全访问 DB。
func (db *DB) Close() {
	if db.onCommitExec != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := db.WaitOnCommit(ctx); err != nil {
			logger := db.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("database close: OnCommit 回调未在宽限期内排空", "msg", err.Error())
		}
		cancel()
	}
	if db.pool != nil {
		db.pool.Close()
	} else if closer, ok := db.q.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
}

// Ping 健康检查用。
func (db *DB) Ping(ctx context.Context) error {
	if db.pool != nil {
		return db.pool.Ping(ctx)
	}
	if p, ok := db.q.(interface{ Ping(context.Context) error }); ok {
		return p.Ping(ctx)
	}
	return errs.NewError("internal_error", "database: 当前后端不支持 Ping")
}

// Pool 返回底层连接池（migrate/healthz 框架内部使用）。
func (db *DB) Pool() *pgxpool.Pool { return db.pool } // 非 pgx 后端返回 nil

// Logger 返回 DB 日志。
func (db *DB) Logger() *slog.Logger { return db.logger }

// QueryRaw 原生查询（返回行集）；MUST 参数化，仅限 Repository 内部使用。
func (db *DB) QueryRaw(ctx context.Context, sql string, args ...any) ([]map[string]any, error) {
	rows, err := db.query(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	defer rows.Close()
	return collectRows(rows)
}

// Acquire 取一条专用连接（迁移 advisory lock 等场景需要持有连接）。
type Conn struct{ c *pgxpool.Conn }

// Exec 在该连接上执行语句。
func (c *Conn) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := c.c.Exec(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Release 归还连接。
func (c *Conn) Release() { c.c.Release() }

func (db *DB) Acquire(ctx context.Context) (*Conn, error) {
	c, err := db.pool.Acquire(ctx)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "database: 获取连接失败")
	}
	return &Conn{c: c}, nil
}

// Raw 执行原生 SQL（Exec 语义，返回受影响行数）；
// MUST 参数化，仅限 Repository/migrate 内部使用（文档 04 §4.1）。
func (db *DB) Raw(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := db.execRaw(ctx, sql, args...)
	if err != nil {
		return 0, wrapDB(err)
	}
	return tag.RowsAffected(), nil
}

// Query 原生查询（Rows）；供 orm 等上层使用，MUST 参数化。
func (db *DB) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	CheckGuard(ctx, db)
	r, err := db.query(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	return r, nil
}

// Exec 原生执行（Result）；供 orm 等上层使用，MUST 参数化。
func (db *DB) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	CheckGuard(ctx, db)
	r, err := db.execRaw(ctx, sql, args...)
	if err != nil {
		return nil, wrapDB(err)
	}
	return r, nil
}

// query/execRaw 统一路由：q 非 nil → q；否则 pool（经 pgxSessionAdapter 适配为 Rows/Result）。
func (db *DB) query(ctx context.Context, sql string, args ...any) (Rows, error) {
	if db.q != nil {
		return queryWithTimeout(ctx, db.queryTimeout, db.q, sql, args...)
	}
	if db.pool == nil {
		return nil, errs.NewError("internal_error", "database: 无可用后端")
	}
	return queryWithTimeout(ctx, db.queryTimeout, pgxSessionAdapter{s: db.pool}, sql, args...)
}

func (db *DB) execRaw(ctx context.Context, sql string, args ...any) (Result, error) {
	if db.q != nil {
		return execWithTimeout(ctx, db.queryTimeout, db.q, sql, args...)
	}
	if db.pool == nil {
		return nil, errs.NewError("internal_error", "database: 无可用后端")
	}
	return execWithTimeout(ctx, db.queryTimeout, pgxSessionAdapter{s: db.pool}, sql, args...)
}

// InTransaction 报告 ctx 是否处于 Transaction 闭包内（诊断用）。
func InTransaction(ctx context.Context) bool { return ctx.Value(txKey{}) != nil }

// CheckGuard WithTxGuard 场景下供 orm 等上层在执行前复用同一检测：
// 事务闭包内经 *DB 执行将 panic（文档 04 §7.2）。
func CheckGuard(ctx context.Context, exec Executor) {
	if db, ok := exec.(*DB); ok && db.guard && InTransaction(ctx) {
		panic(errs.NewError("internal_error",
			"事务内误用 db：请使用 Transaction 闭包参数 tx 操作（文档 04 §7.2，WithTxGuard）"))
	}
}

func errNoExecutor() error {
	return errs.NewError("internal_error", "database: QueryBuilder 未绑定 Executor（请经 db.Table/tx.Table 创建）")
}

func errIdentifier(v string) error {
	return errs.NewError("invalid_argument", fmt.Sprintf("database: 非法标识符 %q", v))
}
