package migrate

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

// CORE-002：批次查询 SQL 表名引用必须方言化。
// PG/SQLite 用双引号，MySQL 用反引号（非 ANSI_QUOTES 模式下双引号是字符串字面量）。
func TestBatchSQLDialectQuoting(t *testing.T) {
	pgSQL, err := batchSQL(database.DialectPostgres)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pgSQL, `FROM "rise_migrations"`) {
		t.Fatalf("PG 应使用双引号: %s", pgSQL)
	}
	sqliteSQL, err := batchSQL(database.DialectSQLite)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sqliteSQL, `FROM "rise_migrations"`) {
		t.Fatalf("SQLite 应使用双引号: %s", sqliteSQL)
	}
	mysqlSQL, err := batchSQL(database.DialectMySQL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mysqlSQL, "FROM `rise_migrations`") {
		t.Fatalf("MySQL 应使用反引号: %s", mysqlSQL)
	}
	if strings.Contains(mysqlSQL, `"rise_migrations"`) {
		t.Fatalf("MySQL 不得再出现双引号引用: %s", mysqlSQL)
	}
}
