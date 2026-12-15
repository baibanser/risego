package database

import (
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Rows 最小行集能力接口（v1.7.0，ADR-025）：供 database/orm 内部逐步收口对
// pgx.Rows 的直接依赖；公开 Executor/SQLTx 签名在 v2.0 前保持不变。
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
	Columns() []string
	Values() ([]any, error)
}

// Result 最小执行结果接口（v1.7.0，ADR-025）。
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

// AdaptRows 将 pgx.Rows 适配为最小 Rows 接口；nil 返回 nil。
func AdaptRows(rows pgx.Rows) Rows {
	if rows == nil {
		return nil
	}
	return pgRowsAdapter{rows: rows}
}

type commandTagResult struct{ affected int64 }

func (r commandTagResult) RowsAffected() int64 { return r.affected }

// AdaptResult 将 pgconn.CommandTag 适配为最小 Result 接口。
func AdaptResult(tag pgconn.CommandTag) Result {
	return commandTagResult{affected: tag.RowsAffected()}
}
