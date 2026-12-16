// Package mysql 实现 MySQL 方言驱动（ADR-012，v1.2.0）：
// 直接实现 database.QueryExecer（返回 database.Rows/Result，v1.7.1 ADR-026 起不再适配 pgx）+ Dialecter + IDInsertExecer，
// 使 database.DB/ORM/migrate 全链路跑在 MySQL 8.0+ 上。
// 依赖隔离：go-sql-driver/mysql 仅此子包引入；queue 仍 PG/Redis-only（ADR-012）。
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	mysqldriver "github.com/go-sql-driver/mysql"
)

// Config MySQL 适配器连接池配置（v1.7.5，ADR-030）。
type Config struct {
	MaxOpenConns    int           // 默认 25（不再硬编码 20）
	MaxIdleConns    int           // 默认 10
	ConnMaxLifetime time.Duration // 默认 5m
	ConnMaxIdleTime time.Duration // 默认 2m
}

// DefaultConfig 返回安全默认连接池配置。
func DefaultConfig() Config {
	return Config{MaxOpenConns: 25, MaxIdleConns: 10, ConnMaxLifetime: 5 * time.Minute, ConnMaxIdleTime: 2 * time.Minute}
}

// Open 打开 MySQL 数据库并返回 database.DB（使用 DefaultConfig）。
// DSN 语义：若用户未指定，追加 parseTime=true&loc=UTC（DATETIME → time.Time）。
func Open(dsn string, opts ...database.DBOption) (*database.DB, error) {
	return OpenWithConfig(dsn, DefaultConfig(), opts...)
}

// OpenWithConfig 以自定义连接池配置打开 MySQL 数据库（v1.7.5）。
func OpenWithConfig(dsn string, cfg Config, opts ...database.DBOption) (*database.DB, error) {
	if dsn == "" {
		return nil, errs.NewError("invalid_argument", "mysql: DSN 不能为空")
	}
	if cfg.MaxOpenConns <= 0 {
		cfg.MaxOpenConns = 25
	}
	if cfg.MaxIdleConns <= 0 {
		cfg.MaxIdleConns = 10
	}
	if cfg.MaxIdleConns > cfg.MaxOpenConns {
		cfg.MaxIdleConns = cfg.MaxOpenConns
	}
	if cfg.ConnMaxLifetime <= 0 {
		cfg.ConnMaxLifetime = 5 * time.Minute
	}
	if cfg.ConnMaxIdleTime <= 0 {
		cfg.ConnMaxIdleTime = 2 * time.Minute
	}
	raw, err := sql.Open("mysql", ensureDSNParams(dsn))
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "mysql: 打开数据库失败")
	}
	raw.SetMaxOpenConns(cfg.MaxOpenConns)
	raw.SetMaxIdleConns(cfg.MaxIdleConns)
	raw.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	raw.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	return database.NewFromQueryExecer(&adapter{db: raw}, opts...), nil
}

// ensureDSNParams 在 DSN 未包含 parseTime 时追加 parseTime=true&loc=UTC
// （已含 ? 用 & 连接；已有 parseTime= 时不改写，保留调用方显式设置）。
func ensureDSNParams(dsn string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.Contains(dsn, "parseTime=") {
		dsn += sep + "parseTime=true&loc=UTC"
	}
	return dsn
}

// classifyErr 将 MySQL 驱动错误映射为框架规范 db.* 错误（v1.7.5）。
func classifyErr(err error) error {
	if err == nil {
		return nil
	}
	var me *mysqldriver.MySQLError
	if errors.As(err, &me) {
		switch me.Number {
		case 1062, 1586: // ER_DUP_ENTRY / ER_DUP_ENTRY_WITH_KEY_NAME
			return errs.ErrUniqueViolation.WithCause(err)
		case 1205, 1213: // ER_LOCK_WAIT_TIMEOUT / ER_LOCK_DEADLOCK
			return errs.ErrDeadlock.WithCause(err)
		}
	}
	return err
}

// adapter 包装 *sql.DB：QueryExecer + Dialecter + IDInsertExecer（ADR-012）。
type adapter struct{ db *sql.DB }

func (a *adapter) Dialect() database.Dialect { return database.DialectMySQL }

// Ping 供 database.DB.Ping 做非 pgx 后端就绪检查（v1.7.7 P1-04）。
func (a *adapter) Ping(ctx context.Context) error { return a.db.PingContext(ctx) }

// Close 关闭底层连接池（v1.7.7：DB.Close 透传）。
func (a *adapter) Close() error { return a.db.Close() }

// PoolStats 返回连接池统计（供 metrics.Collector 采集）。
func (a *adapter) PoolStats() (used, idle, max int) {
	st := a.db.Stats()
	return st.InUse, st.Idle, st.MaxOpenConnections
}

func (a *adapter) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	rows, err := a.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return &sqlRows{rows: rows}, nil
}

func (a *adapter) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return database.ResultFromSQL(sqlStr, res)
}

// ExecReturningID INSERT 后经 driver 同连接 LastInsertId() 取回自增主键（ADR-012 §3）。
func (a *adapter) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return "", classifyErr(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	return fmt.Sprint(id), nil
}

// WithLock 专用连接 GET_LOCK/RELEASE_LOCK（ADR-012 §6：迁移互斥）。
// 无 ctx 截止时间时默认等待 30s；带截止时间时按剩余秒数传入 GET_LOCK（v1.7.9 超时参数化）。
func (a *adapter) WithLock(ctx context.Context, name string, fn func() error) error {
	conn, err := a.db.Conn(ctx)
	if err != nil {
		return errs.Wrap(err, "internal_error", "mysql: 获取专用连接失败")
	}
	defer func() { _ = conn.Close() }()
	timeoutSec := getLockTimeoutSeconds(ctx)
	var got int64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", name, timeoutSec).Scan(&got); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errs.NewError("timeout", "mysql: 等待迁移锁超时")
		}
		return errs.Wrap(err, "internal_error", "mysql: GET_LOCK 失败")
	}
	if got != 1 {
		if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errs.NewError("timeout", "mysql: 等待迁移锁超时")
		}
		return errs.NewError("internal_error", "migrate: 迁移锁被其他实例占用（GET_LOCK 超时）")
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "SELECT RELEASE_LOCK(?)", name)
	}()
	return fn()
}

// getLockTimeoutSeconds 根据 ctx deadline 计算 GET_LOCK 等待秒数（默认 30s，向上取整，至少 1s）。
func getLockTimeoutSeconds(ctx context.Context) int64 {
	const defaultTimeout = 30
	deadline, ok := ctx.Deadline()
	if !ok {
		return defaultTimeout
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return 1
	}
	sec := int64((remaining + time.Second - 1) / time.Second)
	if sec < 1 {
		sec = 1
	}
	return sec
}

// sqlRows 包装 *sql.Rows 实现 database.Rows（与 sqlite 适配器同模式）。
type sqlRows struct {
	rows  *sql.Rows
	cols  []string
	types []*sql.ColumnType
}

func (r *sqlRows) Next() bool             { return r.rows.Next() }
func (r *sqlRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }
func (r *sqlRows) Err() error             { return r.rows.Err() }
func (r *sqlRows) Close()                 { _ = r.rows.Close() }
func (r *sqlRows) Columns() []string {
	_ = r.ensureMeta()
	return r.cols
}

func (r *sqlRows) ensureMeta() error {
	if r.cols == nil {
		cols, err := r.rows.Columns()
		if err != nil {
			return err
		}
		r.cols = cols
	}
	if r.types == nil {
		types, err := r.rows.ColumnTypes()
		if err != nil {
			return err
		}
		r.types = types
	}
	return nil
}

func (r *sqlRows) Values() ([]any, error) {
	if err := r.ensureMeta(); err != nil {
		return nil, err
	}
	n := len(r.cols)
	ptrs := make([]any, n)
	for i := range ptrs {
		ptrs[i] = new(any)
	}
	if err := r.rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	out := make([]any, n)
	for i, p := range ptrs {
		var ct *sql.ColumnType
		if i < len(r.types) {
			ct = r.types[i]
		}
		out[i] = database.NormalizeDriverValue(*p.(*any), ct)
	}
	return out, nil
}

// BeginSQL 开启适配器事务（ADR-014 §2）：隔离级别映射 sql.Level*。
func (a *adapter) BeginSQL(ctx context.Context, isoLevel string) (database.SQLTx, error) {
	var level sql.IsolationLevel
	switch isoLevel {
	case "READ COMMITTED":
		level = sql.LevelReadCommitted
	case "REPEATABLE READ":
		level = sql.LevelRepeatableRead
	case "SERIALIZABLE":
		level = sql.LevelSerializable
	default:
		level = sql.LevelDefault
	}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: level})
	if err != nil {
		return nil, err
	}
	return &mysqlTxer{tx: tx, d: database.DialectMySQL}, nil
}

// mysqlTxer 包装 *sql.Tx 实现 database.SQLTx。
type mysqlTxer struct {
	tx *sql.Tx
	d  database.Dialect
}

func (t *mysqlTxer) Dialect() database.Dialect { return t.d }

func (t *mysqlTxer) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	rows, err := t.tx.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return &sqlRows{rows: rows}, nil
}

func (t *mysqlTxer) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return database.ResultFromSQL(sqlStr, res)
}

func (t *mysqlTxer) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return "", classifyErr(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	return fmt.Sprint(id), nil
}

func (t *mysqlTxer) Commit() error   { return t.tx.Commit() }
func (t *mysqlTxer) Rollback() error { return t.tx.Rollback() }

// v1.7.1（ADR-026）兼容占位：上面类型的 pgx 适配方法已移除；以下导出方法名仅保留
// API surface 连续性（类型未导出、外部不可达），返回类型不再引用 pgx，后续主版本清理。
func (r *sqlRows) RawValues() [][]byte         { return nil }
func (r *sqlRows) FieldDescriptions() []string { return r.Columns() }
func (r *sqlRows) CommandTag() string          { return "" }
func (r *sqlRows) Connection() any             { return nil }
func (r *sqlRows) Conn() any                   { return nil }
func (r *sqlRows) TypeMap() any                { return nil }
