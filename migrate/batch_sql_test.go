package migrate

import (
	"strings"
	"testing"
)

// CORE-002：批次查询 SQL 表名引用使用双引号。
func TestBatchSQLQuoting(t *testing.T) {
	sql, err := batchSQL()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, `FROM "rise_migrations"`) {
		t.Fatalf("应使用双引号: %s", sql)
	}
}
