package database_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

// fakeIDQuerier 扩展 fakeQuerier：实现 IDInsertExecer + Dialecter（MySQL 适配器形态）。
type fakeIDQuerier struct {
	fakeQuerier
	dialect database.Dialect
	lastID  string
}

func (f *fakeIDQuerier) Dialect() database.Dialect { return f.dialect }

func (f *fakeIDQuerier) ExecReturningID(ctx context.Context, sql string, args ...any) (string, error) {
	f.execSQL = append(f.execSQL, sql)
	f.execArgs = append(f.execArgs, args)
	return f.lastID, nil
}

// MySQL 方言断言组（ADR-012）：backtick 引号、? 占位符不改写。
func TestMySQLDialectSQL(t *testing.T) {
	fq := &fakeIDQuerier{dialect: database.DialectMySQL}
	b := database.NewQueryBuilder("user").WithDialect(database.DialectMySQL)
	b.SetQuerierForTest(fq)
	_, _ = b.Where("status", 1).First(context.Background()) // 空集 → 只取 SQL 断言
	sql := fq.querySQL[0]
	if strings.Contains(sql, "$") {
		t.Fatalf("MySQL 占位符不应改写为 $n: %s", sql)
	}
	if !strings.Contains(sql, "`user`") {
		t.Fatalf("MySQL 表名应 backtick: %s", sql)
	}
	if !strings.Contains(sql, "`status` = ?") {
		t.Fatalf("MySQL 列应 backtick + ?: %s", sql)
	}
}

// MySQL Upsert 渲染：ON DUPLICATE KEY UPDATE。
func TestMySQLUpsertSQL(t *testing.T) {
	fq := &fakeIDQuerier{dialect: database.DialectMySQL}
	b := database.NewQueryBuilder("kv").WithDialect(database.DialectMySQL)
	b.SetQuerierForTest(fq)
	if _, err := b.Upsert(context.Background(),
		map[string]any{"k": "a", "v": "1"}, []string{"k"}, []string{"v"}); err != nil {
		t.Fatal(err)
	}
	want := "INSERT INTO `kv` (`k`, `v`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `v` = ?"
	if fq.execSQL[0] != want {
		t.Fatalf("\n got: %s\nwant: %s", fq.execSQL[0], want)
	}
	// 空更新列 → no-op 自赋值
	fq2 := &fakeIDQuerier{dialect: database.DialectMySQL}
	b2 := database.NewQueryBuilder("kv").WithDialect(database.DialectMySQL)
	b2.SetQuerierForTest(fq2)
	if _, err := b2.Upsert(context.Background(), map[string]any{"k": "a"}, []string{"k"}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fq2.execSQL[0], "ON DUPLICATE KEY UPDATE `k` = `k`") {
		t.Fatalf("空更新列应自赋值 no-op: %s", fq2.execSQL[0])
	}
}

// 限定标识符（alias.column）MySQL backtick。
func TestMySQLQualifiedIdent(t *testing.T) {
	q, err := database.QuoteIdent("u.name", database.DialectMySQL)
	if err != nil {
		t.Fatal(err)
	}
	if q != "`u`.`name`" {
		t.Fatalf("MySQL 限定标识符应 backtick: %s", q)
	}
	if _, err := database.QuoteIdent("bad;drop", database.DialectMySQL); err == nil {
		t.Fatal("非法标识符应拒绝")
	}
}

// InsertGetID MySQL 路径：经 IDInsertExecer（无 RETURNING）。
func TestMySQLInsertGetID(t *testing.T) {
	fq := &fakeIDQuerier{dialect: database.DialectMySQL, lastID: "42"}
	b := database.NewQueryBuilder("user").WithDialect(database.DialectMySQL)
	b.SetQuerierForTest(fq)
	id, err := b.InsertGetID(context.Background(), map[string]any{"username": "tom"})
	if err != nil {
		t.Fatal(err)
	}
	if id != 42 {
		t.Fatalf("LastInsertID 应回填: %d", id)
	}
	if strings.Contains(fq.execSQL[0], "RETURNING") {
		t.Fatalf("MySQL 不应生成 RETURNING: %s", fq.execSQL[0])
	}
}
