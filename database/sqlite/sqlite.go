// Package sqlite 是 SQLite 驱动（ADR-010：仅 ORM/测试场景）。
// 经 pgx.Rows/CommandTag 适配器实现 database.QueryExecer，
// 使 database.DB/ORM 全链路跑在 SQLite 上（无需 Docker/PG）。
// queue/migrate/advisory-lock 仍 PG-only。
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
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

func (a *rowsAdapter) Query(ctx context.Context, sqlStr string, args ...any) (pgx.Rows, error) {
	rows, err := a.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return &sqliteRows{rows: rows}, nil
}

func (a *rowsAdapter) Exec(ctx context.Context, sqlStr string, args ...any) (pgconn.CommandTag, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(sqlStr, res)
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

// commandTag 由 SQL 前缀合成 pgconn.CommandTag。
func commandTag(sqlStr string, res sql.Result) (pgconn.CommandTag, error) {
	n, _ := res.RowsAffected()
	var op string
	switch {
	case strings.HasPrefix(strings.TrimSpace(sqlStr), "INSERT"):
		op = "INSERT"
	case strings.HasPrefix(strings.TrimSpace(sqlStr), "UPDATE"):
		op = "UPDATE"
	case strings.HasPrefix(strings.TrimSpace(sqlStr), "DELETE"):
		op = "DELETE"
	default:
		op = "EXEC"
	}
	return pgconn.NewCommandTag(fmt.Sprintf("%s 0 %d", op, n)), nil
}

// sqliteRows 包装 *sql.Rows 实现 pgx.Rows。
type sqliteRows struct {
	rows  *sql.Rows
	cols  []string
	types []*sql.ColumnType
}

// normalizeDriverValue CORE-003：database/sql 文本协议对 VARCHAR/TEXT 等
// 文本类列返回 []byte；按列声明类型统一转换为 string，与 pgx（PG 原生
// string）行为一致。BLOB 系列保持 []byte（不破坏二进制字段语义）；NULL 保持 nil。
func normalizeDriverValue(v any, ct *sql.ColumnType) any {
	b, ok := v.([]byte)
	if !ok || ct == nil {
		return v
	}
	name := strings.ToUpper(ct.DatabaseTypeName())
	if i := strings.IndexByte(name, '('); i >= 0 {
		name = name[:i]
	}
	switch name {
	case "VARCHAR", "CHAR", "NVARCHAR", "NCHAR", "TEXT", "TINYTEXT",
		"MEDIUMTEXT", "LONGTEXT", "ENUM", "SET", "CLOB", "JSON":
		return string(b)
	}
	return v
}

func (r *sqliteRows) Next() bool { return r.rows.Next() }

func (r *sqliteRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }

func (r *sqliteRows) Values() ([]any, error) {
	if r.cols == nil {
		cols, err := r.rows.Columns()
		if err != nil {
			return nil, err
		}
		r.cols = cols
		types, err := r.rows.ColumnTypes()
		if err != nil {
			return nil, err
		}
		r.types = types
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
		out[i] = normalizeDriverValue(*p.(*any), ct)
	}
	return out, nil
}

func (r *sqliteRows) RawValues() [][]byte { return nil }

func (r *sqliteRows) FieldDescriptions() []pgconn.FieldDescription {
	cols, _ := r.rows.Columns()
	fds := make([]pgconn.FieldDescription, len(cols))
	for i, c := range cols {
		fds[i] = pgconn.FieldDescription{Name: c}
	}
	return fds
}

func (r *sqliteRows) CommandTag() pgconn.CommandTag { return pgconn.NewCommandTag("") }
func (r *sqliteRows) Connection() *pgx.Conn         { return nil }
func (r *sqliteRows) Err() error                    { return r.rows.Err() }
func (r *sqliteRows) Close()                        { _ = r.rows.Close() }
func (r *sqliteRows) Conn() *pgx.Conn               { return nil }
func (r *sqliteRows) TypeMap() *pgtype.Map          { return nil }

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

func (t *sqlTxer) Query(ctx context.Context, sqlStr string, args ...any) (pgx.Rows, error) {
	rows, err := t.tx.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return &sqliteRows{rows: rows}, nil
}

func (t *sqlTxer) Exec(ctx context.Context, sqlStr string, args ...any) (pgconn.CommandTag, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(sqlStr, res)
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
