// dialect_util.go — database/sql 后端（MySQL/SQLite adapter）共享的
// 非方言辅助函数（v1.4.0 C1d：消除双份逐行重复实现，逻辑逐行移动）。
package database

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// CommandTagFromSQL 由 SQL 前缀合成 pgconn.CommandTag（database/sql 后端
// 的 Exec 不返回完整 CommandTag）。
func CommandTagFromSQL(sqlStr string, res sql.Result) (pgconn.CommandTag, error) {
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

// NormalizeDriverValue CORE-003：database/sql 文本协议对 VARCHAR/TEXT 等
// 文本类列返回 []byte；按列声明类型统一转换为 string，与 pgx（PG 原生
// string）行为一致。BINARY/VARBINARY/BLOB 系列保持 []byte（不破坏二进制
// 字段语义）；NULL 保持 nil；parseTime=true 下 DATETIME 已是 time.Time。
func NormalizeDriverValue(v any, ct *sql.ColumnType) any {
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
