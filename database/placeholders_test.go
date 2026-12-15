package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// F-04：占位符在构建期按方言直接渲染；WhereRaw 正确跳过引号/注释/dollar-quoted 中的 ?。
func TestPlaceholderRenderingByDialect(t *testing.T) {
	pgSQL, pgArgs, err := database.NewQueryBuilder("user").
		Where("id", 1).
		WhereRaw("note = '?' AND age > ? /* ? */ AND tag = $$?$$", 18).
		SQL()
	if err != nil {
		t.Fatalf("PG SQL: %v", err)
	}
	want := `SELECT * FROM "user" WHERE ("id" = $1) AND (note = '?' AND age > $2 /* ? */ AND tag = $$?$$) LIMIT 0`
	if pgSQL != want {
		t.Fatalf("PG SQL 不符:\n got: %s\nwant: %s", pgSQL, want)
	}
	if len(pgArgs) != 2 || pgArgs[0] != 1 || pgArgs[1] != 18 {
		t.Fatalf("PG args=%v", pgArgs)
	}

	mySQL, myArgs, err := database.NewQueryBuilder("user").WithDialect(database.DialectMySQL).
		Where("id", 1).
		WhereRaw(`note = '?' AND age > ?`, 18).
		SQL()
	if err != nil {
		t.Fatalf("MySQL SQL: %v", err)
	}
	if !strings.Contains(mySQL, "(`id` = ?) AND (note = '?' AND age > ?)") {
		t.Fatalf("MySQL SQL 不符: %s", mySQL)
	}
	if len(myArgs) != 2 {
		t.Fatalf("MySQL args=%v", myArgs)
	}

	// Build 保持 ? 离线形态
	bSQL, _, err := database.NewQueryBuilder("user").Where("id", 1).WhereRaw("age > ?", 18).Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(bSQL, `("id" = ?) AND (age > ?)`) {
		t.Fatalf("Build 应输出通用 ? 占位符: %s", bSQL)
	}
}

// F-04：WhereRaw 占位符数量必须与绑定参数一致，避免静默错位（如 JSONB ? 运算符）。
func TestWhereRawPlaceholderCountValidation(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		args []any
	}{
		{"operator-looks-like-placeholder", "meta ? 'k' AND age > ?", []any{18}},
		{"too-few-args", "age > ? AND name = ?", []any{18}},
		{"too-many-args", "age > ?", []any{18, 19}},
		{"literal-only", "note = '?'", []any{1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := database.NewQueryBuilder("user").WhereRaw(tc.raw, tc.args...).SQL()
			if !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("应返回 invalid_argument，实际: %v", err)
			}
		})
	}
	// 无占位符且无参数仍由 WhereRaw 入口拒绝（既有契约）
	_, _, err := database.NewQueryBuilder("user").WhereRaw("1=1").SQL()
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空参数 WhereRaw 应报错: %v", err)
	}
	// JSONB key exists 使用 jsonb_exists 后不再与占位符冲突
	sql, args, err := database.NewQueryBuilder("doc").
		Where("id", 1).WhereJSONKeyExists("meta", "status").SQL()
	if err != nil || !strings.Contains(sql, `jsonb_exists("meta", $2)`) || len(args) != 2 {
		t.Fatalf("WhereJSONKeyExists 组合: sql=%s args=%v err=%v", sql, args, err)
	}
}

// F-04：写语句的 SET/VALUES 与 WHERE 占位符序号必须连续（PG $n）。
func TestWritePlaceholdersContinueNumbering(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("user").Where("id", 1)
	b.SetQuerierForTest(fq)
	if _, err := b.Update(context.Background(), map[string]any{"name": "tom"}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(fq.execSQL) != 1 {
		t.Fatalf("execSQL=%v", fq.execSQL)
	}
	if fq.execSQL[0] != `UPDATE "user" SET "name" = $1 WHERE ("id" = $2)` {
		t.Fatalf("Update 占位符序号不符: %s", fq.execSQL[0])
	}
	if len(fq.execArgs[0]) != 2 || fq.execArgs[0][0] != "tom" || fq.execArgs[0][1] != 1 {
		t.Fatalf("args=%v", fq.execArgs[0])
	}

	fq2 := &fakeQuerier{}
	b2 := database.NewQueryBuilder("user").Where("id", 1)
	b2.SetQuerierForTest(fq2)
	if _, err := b2.Insert(context.Background(), map[string]any{"name": "tom"}); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if fq2.execSQL[0] != `INSERT INTO "user" ("name") VALUES ($1)` {
		t.Fatalf("Insert SQL 不符: %s", fq2.execSQL[0])
	}

	fq3 := &fakeQuerier{}
	b3 := database.NewQueryBuilder("user").Where("id", 1)
	b3.SetQuerierForTest(fq3)
	if _, err := b3.Increment(context.Background(), "score", 2); err != nil {
		t.Fatalf("Increment: %v", err)
	}
	if fq3.execSQL[0] != `UPDATE "user" SET "score" = "score" + $1 WHERE ("id" = $2)` {
		t.Fatalf("Increment 占位符序号不符: %s", fq3.execSQL[0])
	}
}

// F-04：WhereOrLike 曾写入 vals 导致 args 缺失（同源修复）。
func TestWhereOrLikeArgs(t *testing.T) {
	sql, args, err := database.NewQueryBuilder("user").
		Where("status", 1).WhereOrLike("name", "tom%").
		Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(sql, `OR ("name" LIKE ?)`) || len(args) != 2 || args[1] != "tom%" {
		t.Fatalf("WhereOrLike SQL/args 不符: sql=%s args=%v", sql, args)
	}
}
