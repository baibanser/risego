package database

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Rows 最小行集能力接口（v1.7.0 引入，v1.7.1 起为公开查询接口的返回类型，ADR-025/026）。
// 公开 Executor/SQLTx/QueryExecer/DB/Tx 的 Query/Exec 不再暴露 pgx 类型。
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
	Columns() []string
	Values() ([]any, error)
}

// Result 最小执行结果接口（v1.7.0 引入，v1.7.1 起为公开查询接口的返回类型）。
type Result interface {
	RowsAffected() int64
}

type pgRowsAdapter struct{ rows pgx.Rows }

func (a pgRowsAdapter) Next() bool             { return a.rows.Next() }
func (a pgRowsAdapter) Scan(dest ...any) error { return a.rows.Scan(dest...) }
func (a pgRowsAdapter) Err() error             { return a.rows.Err() }
func (a pgRowsAdapter) Close()                 { a.rows.Close() }
func (a pgRowsAdapter) Columns() []string {
	fds := a.rows.FieldDescriptions()
	out := make([]string, len(fds))
	for i, fd := range fds {
		out[i] = string(fd.Name)
	}
	return out
}
func (a pgRowsAdapter) Values() ([]any, error) { return a.rows.Values() }

func adaptPGXRows(rows pgx.Rows) Rows {
	if rows == nil {
		return nil
	}
	return pgRowsAdapter{rows: rows}
}

type commandTagResult struct{ affected int64 }

func (r commandTagResult) RowsAffected() int64 { return r.affected }

func adaptPGXResult(tag pgconn.CommandTag) Result {
	return commandTagResult{affected: tag.RowsAffected()}
}

// AdaptRows 将已支持的行集适配为最小 Rows 接口（nil 返回 nil）。
// v1.7.1（ADR-026）：参数改为 any 以保持公开签名不依赖 pgx；内部识别 Rows 与 pgx.Rows。
func AdaptRows(v any) Rows {
	if v == nil {
		return nil
	}
	if r, ok := v.(Rows); ok {
		return r
	}
	if r, ok := v.(pgx.Rows); ok {
		return adaptPGXRows(r)
	}
	return nil
}

// AdaptResult 将已支持的执行结果适配为最小 Result 接口（nil 返回 nil）。
// v1.7.1（ADR-026）：参数改为 any 以保持公开签名不依赖 pgx；内部识别 Result 与 pgconn.CommandTag。
func AdaptResult(v any) Result {
	if v == nil {
		return nil
	}
	if r, ok := v.(Result); ok {
		return r
	}
	if tag, ok := v.(pgconn.CommandTag); ok {
		return adaptPGXResult(tag)
	}
	return nil
}

// pgxSession 是 pgxpool.Pool 与 pgx.Tx 共同的最小原始查询能力（仅 database 内部使用）。
type pgxSession interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pgxSessionAdapter 将 pgx 池/事务的结果适配为公开的 Rows/Result 契约。
type pgxSessionAdapter struct{ s pgxSession }

func (a pgxSessionAdapter) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	rows, err := a.s.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return adaptPGXRows(rows), nil
}

func (a pgxSessionAdapter) Exec(ctx context.Context, sql string, args ...any) (Result, error) {
	tag, err := a.s.Exec(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return adaptPGXResult(tag), nil
}
