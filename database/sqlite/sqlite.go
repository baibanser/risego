// Package sqlite 是 SQLite 驱动（ADR-010：仅 ORM/测试场景）。
// 直接实现 database.QueryExecer（返回 database.Rows/Result，v1.7.1 ADR-026 起不再适配 pgx），
// 使 database.DB/ORM 全链路跑在 SQLite 上（无需 Docker/PG）。
// queue/migrate/advisory-lock 仍 PG-only。
package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	_ "modernc.org/sqlite"
)

// Open 打开 SQLite 数据库并返回 database.DB。
func Open(path string, opts ...database.DBOption) (*database.DB, error) {
	if path == "" {
		return nil, errs.NewError("invalid_argument", "sqlite: 数据库路径不能为空")
	}
	raw, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "sqlite: 打开数据库失败")
	}
	return database.NewFromQueryExecer(&rowsAdapter{db: raw}, opts...), nil
}

// rowsAdapter 包装 *sql.DB：QueryExecer + Dialecter + IDInsertExecer（ADR-012）。
type rowsAdapter struct{ db *sql.DB }

func (a *rowsAdapter) Dialect() database.Dialect { return database.DialectSQLite }

func (a *rowsAdapter) Query(ctx context.Context, sqlStr string, args ...any) (database.Rows, error) {
	rows, err := a.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return &sqliteRows{rows: rows}, nil
}

func (a *rowsAdapter) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return database.ResultFromSQL(sqlStr, res)
}

// ExecReturningID INSERT 后经 driver 同连接 LastInsertId()（ADR-012 §3）。
func (a *rowsAdapter) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return "", err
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
		return nil, err
	}
	return &sqliteRows{rows: rows}, nil
}

func (t *sqlTxer) Exec(ctx context.Context, sqlStr string, args ...any) (database.Result, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return database.ResultFromSQL(sqlStr, res)
}

func (t *sqlTxer) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return "", err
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
