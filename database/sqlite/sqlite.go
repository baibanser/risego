// Package sqlite 是 SQLite 驱动（ADR-010：仅 ORM/测试场景）。
// 直接实现 database.QueryExecer（返回 database.Rows/Result，v1.7.1 ADR-026 起不再适配 pgx），
// 使 database.DB/ORM 全链路跑在 SQLite 上（无需 Docker/PG）。
// queue/migrate/advisory-lock 仍 PG-only。
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	sqlite "modernc.org/sqlite"
)

// Config SQLite 适配器配置（v1.7.5，ADR-030）。
type Config struct {
	MaxOpenConns       int           // 默认 1（单写者，避免并发写 SQLITE_BUSY）
	BusyTimeout        time.Duration // 默认 5s
	DisableForeignKeys bool          // 默认 false（启用 foreign_keys=ON）
}

// DefaultConfig 返回安全默认配置。
func DefaultConfig() Config {
	return Config{MaxOpenConns: 1, BusyTimeout: 5 * time.Second}
}

// Open 打开 SQLite 数据库并返回 database.DB（使用 DefaultConfig：WAL、busy_timeout=5s、
// foreign_keys=ON、单连接并 Ping 校验）。
func Open(path string, opts ...database.DBOption) (*database.DB, error) {
	return OpenWithConfig(path, DefaultConfig(), opts...)
}

// OpenWithConfig 以自定义配置打开 SQLite 数据库（v1.7.5）。
func OpenWithConfig(path string, cfg Config, opts ...database.DBOption) (*database.DB, error) {
	if path == "" {
		return nil, errs.NewError("invalid_argument", "sqlite: 数据库路径不能为空")
	}
	if cfg.MaxOpenConns <= 0 {
		cfg.MaxOpenConns = 1
	}
	if cfg.BusyTimeout <= 0 {
		cfg.BusyTimeout = 5 * time.Second
	}
	fk := "1"
	if cfg.DisableForeignKeys {
		fk = "0"
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	dsn := path + sep + "_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(" + strconv.FormatInt(cfg.BusyTimeout.Milliseconds(), 10) + ")" +
		"&_pragma=foreign_keys(" + fk + ")"
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "sqlite: 打开数据库失败")
	}
	raw.SetMaxOpenConns(cfg.MaxOpenConns)
	raw.SetMaxIdleConns(cfg.MaxOpenConns)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.PingContext(ctx); err != nil {
		_ = raw.Close()
		return nil, errs.Wrap(err, "internal_error", "sqlite: 连接数据库失败")
	}
	return database.NewFromQueryExecer(&rowsAdapter{db: raw}, opts...), nil
}

// classifyErr 将 SQLite 驱动错误映射为框架规范 db.* 错误（v1.7.5）。
func classifyErr(err error) error {
	if err == nil {
		return nil
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case 1555, 2067: // SQLITE_CONSTRAINT_PRIMARYKEY / UNIQUE
			return errs.ErrUniqueViolation.WithCause(err)
		case 5, 6, 261, 262, 517: // BUSY / LOCKED / BUSY_SNAPSHOT / LOCKED_SHAREDCACHE
			return errs.ErrDeadlock.WithCause(err)
		}
	}
	return err
}

// rowsAdapter 包装 *sql.DB：QueryExecer + Dialecter + IDInsertExecer（ADR-012）。
type rowsAdapter struct{ db *sql.DB }

func (a *rowsAdapter) Dialect() database.Dialect { return database.DialectSQLite }

// Ping 供 database.DB.Ping 做非 pgx 后端就绪检查（v1.7.7 P1-04）。
func (a *rowsAdapter) Ping(ctx context.Context) error { return a.db.PingContext(ctx) }

// Close 关闭底层连接池（v1.7.7：DB.Close 透传）。
func (a *rowsAdapter) Close() error { return a.db.Close() }

// PoolStats 返回连接池统计（供 metrics.Collector 采集）。
func (a *rowsAdapter) PoolStats() (used, idle, max int) {
	st := a.db.Stats()
	return st.InUse, st.Idle, st.MaxOpenConnections
}

func (a *rowsAdapter) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	rows, err := a.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return &sqliteRows{rows: rows}, nil
}

func (a *rowsAdapter) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return database.ResultFromSQL(sqlStr, res)
}

// ExecReturningID INSERT 后经 driver 同连接 LastInsertId()（ADR-012 §3）。
func (a *rowsAdapter) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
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

// WithLock SQLite 单写者：迁移互斥由引擎保证，no-op（ADR-012 §6）。
func (a *rowsAdapter) WithLock(ctx context.Context, name string, fn func() error) error {
	return fn()
}

// sqliteRows 包装 *sql.Rows 实现 database.Rows。
type sqliteRows struct {
	rows  *sql.Rows
	cols  []string
	types []*sql.ColumnType
}

func (r *sqliteRows) Next() bool { return r.rows.Next() }

func (r *sqliteRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }

func (r *sqliteRows) ensureMeta() error {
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

func (r *sqliteRows) Values() ([]any, error) {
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

func (r *sqliteRows) Columns() []string {
	_ = r.ensureMeta()
	return r.cols
}

func (r *sqliteRows) Err() error { return r.rows.Err() }
func (r *sqliteRows) Close()     { _ = r.rows.Close() }

// BeginSQL 开启适配器事务（ADR-014 §2）：SQLite 忽略隔离级别（LevelDefault）。
func (a *rowsAdapter) BeginSQL(ctx context.Context, _ string) (database.SQLTx, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sqlTxer{tx: tx, d: database.DialectSQLite}, nil
}

// sqlTxer 包装 *sql.Tx 实现 database.SQLTx（Query/Exec/Commit/Rollback + IDInsertExecer）。
type sqlTxer struct {
	tx *sql.Tx
	d  database.Dialect
}

func (t *sqlTxer) Dialect() database.Dialect { return t.d }

func (t *sqlTxer) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	rows, err := t.tx.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return &sqliteRows{rows: rows}, nil
}

func (t *sqlTxer) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, classifyErr(err)
	}
	return database.ResultFromSQL(sqlStr, res)
}

func (t *sqlTxer) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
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

func (t *sqlTxer) Commit() error   { return t.tx.Commit() }
func (t *sqlTxer) Rollback() error { return t.tx.Rollback() }

// v1.7.1（ADR-026）兼容占位：上面类型的 pgx 适配方法已移除；以下导出方法名仅保留
// API surface 连续性（类型未导出、外部不可达），返回类型不再引用 pgx，后续主版本清理。
func (r *sqliteRows) RawValues() [][]byte         { return nil }
func (r *sqliteRows) FieldDescriptions() []string { return r.Columns() }
func (r *sqliteRows) CommandTag() string          { return "" }
func (r *sqliteRows) Connection() any             { return nil }
func (r *sqliteRows) Conn() any                   { return nil }
func (r *sqliteRows) TypeMap() any                { return nil }
