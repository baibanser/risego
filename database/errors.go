package database

import (
	"errors"

	"github.com/baibanser/risego/v2/errs"
	"github.com/jackc/pgx/v5/pgconn"
)

// isSerializationFailure 判定序列化冲突/死锁（40001/40P01，文档 04 §7.7）。
func isSerializationFailure(err error) bool {
	if errors.Is(err, errs.ErrDeadlock) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01"
	}
	return false
}
