package database_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
)

// v1.7.4 P-05：Count 支持 Alias 与 Join。
func TestCountWithAliasAndJoins(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").Alias("u").
		Join("wallet", database.On("u.id", "=", "wallet.user_id")).
		Where("u.status", 1)
	b.SetQuerierForTest(fq)
	if _, err := b.Count(context.Background()); err != nil {
		t.Fatalf("Count: %v", err)
	}
	sql := fq.querySQL[0]
	for _, want := range []string{
		`SELECT count(*) FROM "user" AS "u"`,
		`JOIN "wallet" ON "u"."id" = "wallet"."user_id"`,
		`WHERE ("u"."status" = $1)`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("Count SQL 缺少 %q: %s", want, sql)
		}
	}
}

// v1.7.4 P-05：Insert/InsertGetID/Update 列顺序稳定（按列名排序）。
func TestWriteSQLColumnOrderStable(t *testing.T) {
	for i := 0; i < 20; i++ {
		fq := &fakeQuerier{}
		b := database.NewQueryBuilder("user").Where("id", 1)
		b.SetQuerierForTest(fq)
		if _, err := b.Update(context.Background(), map[string]any{"zeta": 1, "alpha": 2, "mid": 3}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if got := fq.execSQL[0]; got != `UPDATE "user" SET "alpha" = $1, "mid" = $2, "zeta" = $3 WHERE ("id" = $4)` {
			t.Fatalf("Update 列序应稳定排序: %s", got)
		}
		if len(fq.execArgs[0]) != 4 || fq.execArgs[0][0] != 2 || fq.execArgs[0][1] != 3 || fq.execArgs[0][2] != 1 {
			t.Fatalf("Update args 顺序不符: %v", fq.execArgs[0])
		}

		fq2 := &fakeQuerier{}
		b2 := database.NewQueryBuilder("user")
		b2.SetQuerierForTest(fq2)
		if _, err := b2.Insert(context.Background(), map[string]any{"zeta": 1, "alpha": 2}); err != nil {
			t.Fatalf("Insert: %v", err)
		}
		if fq2.execSQL[0] != `INSERT INTO "user" ("alpha", "zeta") VALUES ($1, $2)` {
			t.Fatalf("Insert 列序应稳定排序: %s", fq2.execSQL[0])
		}
	}
}

// v1.7.4 P-05：InsertAll 按方言参数上限/列数动态分块（宽表不超 65535 参数）。
func TestInsertAllWideTableDynamicChunk(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("wide")
	b.SetQuerierForTest(fq)
	cols := 132
	row := make(map[string]any, cols)
	for c := 0; c < cols; c++ {
		row["col_"+itoa(c)] = c
	}
	rows := make([]map[string]any, 500)
	for i := range rows {
		rows[i] = row
	}
	n, err := b.InsertAll(context.Background(), rows)
	if err != nil || n != 500 {
		t.Fatalf("InsertAll: %d %v", n, err)
	}
	// 500*132=66000 > 65535 → 每块 <= 496 行 → 2 块
	if len(fq.execSQL) != 2 {
		t.Fatalf("宽表应动态分块为 2 块，实际 %d", len(fq.execSQL))
	}
	for i, args := range fq.execArgs {
		if len(args) > 65535 {
			t.Fatalf("第 %d 块参数数超过 65535: %d", i, len(args))
		}
	}
	// 132 列 + 5 行时第一块 496 行；参数数检查
	if len(fq.execArgs[0]) > 496*cols {
		t.Fatalf("第一块参数数不符: %d", len(fq.execArgs[0]))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// v1.7.4 P-05：WhereIn 参数数量显式上限。
func TestWhereInCap(t *testing.T) {
	vals := make([]any, 5001)
	for i := range vals {
		vals[i] = i
	}
	_, _, err := database.NewQueryBuilder("user").WhereIn("id", vals...).SQL()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("超过 WhereIn 上限应返回 invalid_argument: %v", err)
	}
	// 5000 边界仍允许构建
	vals = vals[:5000]
	if _, _, err := database.NewQueryBuilder("user").WhereIn("id", vals...).SQL(); err != nil {
		t.Fatalf("5000 参数应允许: %v", err)
	}
}

// v1.7.4 P-05：慢查询输出结构化 Warn 日志（SQLite 真执行触发 observe）。
func TestSlowQueryLogsWarn(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db, err := sqlite.Open(t.TempDir()+"/slow.db",
		database.WithLogger(logger), database.WithSlowQueryThreshold(time.Nanosecond))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "slow_t" (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("slow_t").NoLimit().Get(ctx); err != nil {
		t.Fatalf("查询: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "slow query") || !strings.Contains(out, "table=slow_t") {
		t.Fatalf("慢查询应输出结构化日志: %s", out)
	}
}
