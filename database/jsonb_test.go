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
	if !strings.Contains(sql, `"meta"->>'$.status' = $1`) {
		t.Fatalf("JSONPath SQL 不符: %s", sql)
	}
	if len(args) != 1 || args[0] != "active" {
		t.Fatalf("args=%v", args)
	}
	_, _, err := database.NewQueryBuilder("doc").WhereJSONPath("meta", "$.x", "OR", 1).Build()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("op 白名单外应报错")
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
	if !strings.Contains(sql, `OR ("meta"->>'$.type' = $2)`) {
		t.Fatalf("OrJSONPath 不符: %s", sql)
	}
	if len(args) != 2 {
		t.Fatalf("args=%v", args)
	}
}
