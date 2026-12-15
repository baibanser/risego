package database_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

// ---- v1.4.0 C2：JSON Contains/KeyExists 非 PG 守卫 ----

func TestJSONContainsKeyExistsPGOnly(t *testing.T) {
	mysql := database.NewQueryBuilder("doc").WithDialect(database.DialectMySQL)
	mysql.WhereJSONContains("meta", []string{"a"})
	if _, _, err := mysql.SQL(); err == nil || !strings.Contains(err.Error(), "仅支持 PostgreSQL") {
		t.Fatalf("MySQL WhereJSONContains 应报错: %v", err)
	}
	mysql2 := database.NewQueryBuilder("doc").WithDialect(database.DialectMySQL)
	mysql2.WhereJSONKeyExists("meta", "level")
	if _, _, err := mysql2.SQL(); err == nil || !strings.Contains(err.Error(), "仅支持 PostgreSQL") {
		t.Fatalf("MySQL WhereJSONKeyExists 应报错: %v", err)
	}
	mysql3 := database.NewQueryBuilder("doc").WithDialect(database.DialectMySQL)
	mysql3.OrJSONContains("meta", []string{"a"})
	if _, _, err := mysql3.SQL(); err == nil || !strings.Contains(err.Error(), "仅支持 PostgreSQL") {
		t.Fatalf("MySQL OrJSONContains 应报错: %v", err)
	}
	sqlite := database.NewQueryBuilder("doc").WithDialect(database.DialectSQLite)
	sqlite.WhereJSONContains("meta", 1)
	if _, _, err := sqlite.SQL(); err == nil || !strings.Contains(err.Error(), "仅支持 PostgreSQL") {
		t.Fatalf("SQLite WhereJSONContains 应报错: %v", err)
	}
}

func TestJSONContainsPGUnaffected(t *testing.T) {
	pg := database.NewQueryBuilder("doc") // 缺省 DialectPostgres
	pg.WhereJSONContains("meta", []string{"a"}).WhereJSONKeyExists("meta", "level")
	sql, args, err := pg.SQL()
	if err != nil {
		t.Fatalf("PG 渲染回归: %v", err)
	}
	if !strings.Contains(sql, `@>`) || !strings.Contains(sql, `jsonb_exists("meta", $2)`) {
		t.Fatalf("PG 渲染形态不符: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("args=%v", args)
	}
}
