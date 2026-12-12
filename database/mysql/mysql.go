// Package mysql 实现 MySQL 方言驱动（ADR-012，v1.2.0）：
// 经 pgx.Rows/CommandTag 适配器实现 database.QueryExecer + Dialecter + IDInsertExecer，
// 使 database.DB/ORM/migrate 全链路跑在 MySQL 8.0+ 上。
// 依赖隔离：go-sql-driver/mysql 仅此子包引入；queue 仍 PG/Redis-only（ADR-012）。
package mysql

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

	_ "github.com/go-sql-driver/mysql"
)

// Open 打开 MySQL 数据库并返回 database.DB。
// DSN 语义：若用户未指定，追加 parseTime=true&loc=UTC（DATETIME → time.Time）。
func Open(dsn string, opts ...database.DBOption) (*database.DB, error) {
	if dsn == "" {
		return nil, errs.NewError("invalid_argument", "mysql: DSN 不能为空")
	}
	// 追加连接参数（已含? 用 & 否则 ?；parseTime 保证 DATETIME 解析为 time.Time）
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	if !strings.Contains(dsn, "parseTime=") {
		dsn += sep + "parseTime=true&loc=UTC"
	}
	raw, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "mysql: 打开数据库失败")
	}
	raw.SetMaxOpenConns(20)
	return database.NewFromQueryExecer(&adapter{db: raw}, opts...), nil
}

// adapter 包装 *sql.DB：QueryExecer + Dialecter + IDInsertExecer（ADR-012）。
type adapter struct{ db *sql.DB }

func (a *adapter) Dialect() database.Dialect { return database.DialectMySQL }

func (a *adapter) Query(ctx context.Context, sqlStr string, args ...any) (pgx.Rows, error) {
	rows, err := a.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return &sqlRows{rows: rows}, nil
}

func (a *adapter) Exec(ctx context.Context, sqlStr string, args ...any) (pgconn.CommandTag, error) {
	res, err := a.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(sqlStr, res)
}

// ExecReturningID INSERT 后经 driver 同连接 LastInsertId() 取回自增主键（ADR-012 §3）。
func (a *adapter) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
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

// WithLock 专用连接 GET_LOCK/RELEASE_LOCK（ADR-012 §6：迁移互斥）。
// GET_LOCK 返回 1 = 获取成功；0 = 超时（30s）被其他实例占用。
func (a *adapter) WithLock(ctx context.Context, name string, fn func() error) error {
	conn, err := a.db.Conn(ctx)
	if err != nil {
		return errs.Wrap(err, "internal_error", "mysql: 获取专用连接失败")
	}
	defer func() { _ = conn.Close() }()
	var got int64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 30)", name).Scan(&got); err != nil {
		return errs.Wrap(err, "internal_error", "mysql: GET_LOCK 失败")
	}
	if got != 1 {
		return errs.NewError("internal_error", "migrate: 迁移锁被其他实例占用（GET_LOCK 超时）")
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "SELECT RELEASE_LOCK(?)", name)
	}()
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

// sqlRows 包装 *sql.Rows 实现 pgx.Rows（与 sqlite 适配器同模式）。
type sqlRows struct {
	rows  *sql.Rows
	cols  []string
	types []*sql.ColumnType
}

// normalizeDriverValue CORE-003：database/sql 文本协议对 VARCHAR/TEXT 等
// 文本类列返回 []byte；按列声明类型统一转换为 string，与 pgx（PG 原生
// string）行为一致。BINARY/VARBINARY/BLOB 系列保持 []byte（不破坏二进制
// 字段语义）；NULL 保持 nil；parseTime=true 下 DATETIME 已是 time.Time。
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

func (r *sqlRows) Next() bool                    { return r.rows.Next() }
func (r *sqlRows) Scan(dest ...any) error        { return r.rows.Scan(dest...) }
func (r *sqlRows) Err() error                    { return r.rows.Err() }
func (r *sqlRows) Close()                        { _ = r.rows.Close() }
func (r *sqlRows) RawValues() [][]byte           { return nil }
func (r *sqlRows) CommandTag() pgconn.CommandTag { return pgconn.NewCommandTag("") }
func (r *sqlRows) Connection() *pgx.Conn         { return nil }
func (r *sqlRows) Conn() *pgx.Conn               { return nil }
func (r *sqlRows) TypeMap() *pgtype.Map          { return nil }

func (r *sqlRows) Values() ([]any, error) {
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

func (r *sqlRows) FieldDescriptions() []pgconn.FieldDescription {
	cols, _ := r.rows.Columns()
	fds := make([]pgconn.FieldDescription, len(cols))
	for i, c := range cols {
		fds[i] = pgconn.FieldDescription{Name: c}
	}
	return fds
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

func (t *mysqlTxer) Query(ctx context.Context, sqlStr string, args ...any) (pgx.Rows, error) {
	rows, err := t.tx.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	return &sqlRows{rows: rows}, nil
}

func (t *mysqlTxer) Exec(ctx context.Context, sqlStr string, args ...any) (pgconn.CommandTag, error) {
	res, err := t.tx.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return commandTag(sqlStr, res)
}

func (t *mysqlTxer) ExecReturningID(ctx context.Context, sqlStr string, args ...any) (string, error) {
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

func (t *mysqlTxer) Commit() error   { return t.tx.Commit() }
func (t *mysqlTxer) Rollback() error { return t.tx.Rollback() }
