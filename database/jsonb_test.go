package database_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

func TestWhereJSONPath(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("doc").
		WhereJSONPath("meta", "$.status", "=", "active"))
	// SEC-001：path 参数化，段数组作为绑定参数，SQL 中不出现 path 字面量。
	if !strings.Contains(sql, `"meta" #>> $1 = $2`) {
		t.Fatalf("JSONPath SQL 不符: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("args=%v", args)
	}
	segs, ok := args[0].([]string)
	if !ok || len(segs) != 1 || segs[0] != "status" {
		t.Fatalf("path 段参数不符: %v", args[0])
	}
	if args[1] != "active" {
		t.Fatalf("args[1]=%v", args[1])
	}
	// 多段路径：$.a.b[0] → 段数组绑定。
	sql, args = build(t, database.NewQueryBuilder("doc").
		WhereJSONPath("meta", "$.a.b[0]", "=", 1))
	if !strings.Contains(sql, `"meta" #>> $1 = $2`) {
		t.Fatalf("多段 JSONPath SQL 不符: %s", sql)
	}
	segs, ok = args[0].([]string)
	if !ok || len(segs) != 3 || segs[0] != "a" || segs[1] != "b" || segs[2] != "0" {
		t.Fatalf("多段 path 参数不符: %v", args[0])
	}
	_, _, err := database.NewQueryBuilder("doc").WhereJSONPath("meta", "$.x", "OR", 1).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("op 白名单外应报错")
	}
}

// TestWhereJSONPathInjection SEC-001 回归：恶意 path 一律拒绝，不得改变 SQL 结构。
func TestWhereJSONPathInjection(t *testing.T) {
	malicious := []string{
		`$.x' OR '1'='1`,
		`$.x' OR 1=1 --`,
		`$;DROP TABLE users`,
		`$ UNION SELECT 1`,
		"$.a`b",
		"$..a",
		"$.a..b",
		"$[abc]",
		"$.a.",
		".a",
		"a.b",
		"",
		"$",
		`$.a"b`,
		`$'--`,
	}
	for _, p := range malicious {
		_, _, err := database.NewQueryBuilder("doc").WhereJSONPath("meta", p, "=", "v").Build()
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("恶意 path %q 应被拒绝, got err=%v", p, err)
		}
	}
}

// TestWhereJSONPathDialect MySQL/SQLite 保留既有 ->> 字面语法（path 已严格校验）。
func TestWhereJSONPathDialect(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("doc").WithDialect(database.DialectMySQL).
		WhereJSONPath("meta", "$.status", "=", "active"))
	if !strings.Contains(sql, "`meta`->>'$.status' = $1") {
		t.Fatalf("MySQL JSONPath SQL 不符: %s", sql)
	}
	if len(args) != 1 || args[0] != "active" {
		t.Fatalf("args=%v", args)
	}
	_, _, err := database.NewQueryBuilder("doc").WithDialect(database.DialectMySQL).
		WhereJSONPath("meta", `$.x' OR '1'='1`, "=", "v").Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("MySQL 方言恶意 path 也应被拒绝")
	}
}

func TestWhereJSONContains(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("doc").WhereJSONContains("meta", map[string]any{"k": "v"}))
	if !strings.Contains(sql, `"meta" @> $1`) {
		t.Fatalf("JSONContains SQL 不符: %s", sql)
	}
	if len(args) != 1 {
		t.Fatalf("args=%v", args)
	}
}

func TestWhereJSONKeyExists(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("doc").WhereJSONKeyExists("meta", "status"))
	if !strings.Contains(sql, `"meta" $1`) {
		t.Fatalf("JSONKeyExists SQL 不符: %s", sql)
	}
	if args[0] != "status" {
		t.Fatalf("args=%v", args)
	}
}

func TestOrJSONPath(t *testing.T) {
	sql, args := build(t, database.NewQueryBuilder("doc").
		Where("status", 1).
		OrJSONPath("meta", "$.type", "=", "admin"))
	if !strings.Contains(sql, `OR ("meta" #>> $2 = $3)`) {
		t.Fatalf("OrJSONPath 不符: %s", sql)
	}
	if len(args) != 3 {
		t.Fatalf("args=%v", args)
	}
}
