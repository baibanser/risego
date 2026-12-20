// Package decimal 提供 shopspring/decimal 的 pgx codec 注册（v1.1.2，ADR-010/011 依赖隔离原则）：
// shopspring/decimal 与 jackc/pgx-shopspring-decimal 仅此子包引入，核心 database 包零第三方依赖。
//
// 用法：
//
//	import decimalpg "github.com/baibanser/risego/v2/database/decimal"
//	pool, err := database.Open(ctx, database.Options{DSN: dsn, AfterConnect: decimalpg.Register})
//
// 注册后 NUMERIC 列扫描返回 decimal.Decimal，orm setValue 同型直通（零改动）。
package decimal

import (
	"context"

	pgxdecimal "github.com/jackc/pgx-shopspring-decimal"
	"github.com/jackc/pgx/v5"
)

// Register 连接建立时注册 decimal codec（作为 database.Options.AfterConnect 注入）。
func Register(_ context.Context, conn *pgx.Conn) error {
	pgxdecimal.Register(conn.TypeMap())
	return nil
}
