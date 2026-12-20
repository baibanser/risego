package orm

import "github.com/baibanser/risego/v2/database"

// wrapDB 委托 database.WrapError，保持唯一冲突/死锁错误码映射一致，
// 且 ORM 不再直接依赖 pgx/pgconn（v1.7.1，ADR-026）。
func wrapDB(err error) error {
	return database.WrapError(err)
}
