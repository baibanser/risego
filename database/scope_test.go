package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func buildTestSQL(t *testing.T, b *database.QueryBuilder) (string, []any) {
	t.Helper()
	if !b.HasExplicitLimit() {
		b.NoLimit() // SQL 形状用例显式不限行；默认严格由 query_range_default_test 覆盖
	}
	sql, args, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return sql, args
}

func TestScopeWhereProtectedFromOr(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").
		Where("status", 1).
		WhereOr("status", 2).
		ScopeWhere("tenant_id", "t1").
		Where("amount", 10).
		Limit(5))
	want := `SELECT * FROM "orders" WHERE (("status" = ?) OR ("status" = ?) AND ("amount" = ?)) AND ("tenant_id" = ?) LIMIT 5`
	if sql != want {
		t.Fatalf("SQL 不符合期望:\n got: %s\nwant: %s", sql, want)
	}
	if len(args) != 4 || args[3] != "t1" || args[2] != 10 {
		t.Fatalf("参数顺序错误: %#v", args)
	}
	if strings.Contains(strings.ReplaceAll(sql, `("tenant_id" = ?)`, ""), "t1") {
		t.Fatal("租户值不应内联到 SQL")
	}
}

func TestScopeWhereOnlyAndMultiple(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1").Limit(2))
	want := `SELECT * FROM "orders" WHERE ("tenant_id" = ?) LIMIT 2`
	if sql != want {
		t.Fatalf("单作用域条件: got %s want %s", sql, want)
	}
	if len(args) != 1 || args[0] != "t1" {
		t.Fatalf("参数错误: %#v", args)
	}
	sql, args = buildTestSQL(t, database.NewQueryBuilder("orders").
		Where("status", 1).
		ScopeWhere("tenant_id", "t1").
		ScopeWhere("org_id", "o1").
		Limit(2))
	want = `SELECT * FROM "orders" WHERE ("status" = ?) AND ("tenant_id" = ?) AND ("org_id" = ?) LIMIT 2`
	if sql != want {
		t.Fatalf("多作用域条件: got %s want %s", sql, want)
	}
	if len(args) != 3 || args[1] != "t1" || args[2] != "o1" {
		t.Fatalf("参数错误: %#v", args)
	}
}

func TestScopeWhereUpdateDeleteCountAndClone(t *testing.T) {
	b := database.NewQueryBuilder("orders").Where("id", 7).ScopeWhere("tenant_id", "t1")
	fq := &fakeQuerier{}
	cl := b.Clone()
	cl.SetQuerierForTest(fq)
	if _, err := cl.Update(contextBG(), map[string]any{"status": 2}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	want := `UPDATE "orders" SET "status" = $1 WHERE ("id" = $2) AND ("tenant_id" = $3)`
	if len(fq.execSQL) != 1 || fq.execSQL[0] != want || len(fq.execArgs[0]) != 3 || fq.execArgs[0][2] != "t1" {
		t.Fatalf("Update SQL 错误: %v args=%#v", fq.execSQL, fq.execArgs)
	}
	fq2 := &fakeQuerier{}
	d := database.NewQueryBuilder("orders").Where("id", 7).ScopeWhere("tenant_id", "t1")
	d.SetQuerierForTest(fq2)
	if _, err := d.Delete(contextBG()); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	want = `DELETE FROM "orders" WHERE ("id" = $1) AND ("tenant_id" = $2)`
	if len(fq2.execSQL) != 1 || fq2.execSQL[0] != want || len(fq2.execArgs[0]) != 2 || fq2.execArgs[0][1] != "t1" {
		t.Fatalf("Delete SQL 错误: %v args=%#v", fq2.execSQL, fq2.execArgs)
	}
	// Clone 深拷贝作用域条件：向副本追加条件不影响原构造器。
	cl = b.Clone()
	cl.Where("x", 1)
	if got, _ := buildTestSQL(t, b); got != `SELECT * FROM "orders" WHERE ("id" = ?) AND ("tenant_id" = ?)` {
		t.Fatalf("Clone 修改污染原构造器: %s", got)
	}
	if got, _ := buildTestSQL(t, cl); !strings.Contains(got, `("x" = ?)`) || !strings.Contains(got, `("tenant_id" = ?)`) {
		t.Fatalf("Clone 应保留作用域条件: %s", got)
	}
	// 仅作用域条件即可作为受保护的 WHERE（ADR-048 行级隔离批量更新场景）。
	fq3 := &fakeQuerier{}
	d3 := database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1")
	d3.SetQuerierForTest(fq3)
	if _, err := d3.Update(contextBG(), map[string]any{"status": 1}); err != nil {
		t.Fatalf("仅 ScopeWhere 的 Update 应允许: %v", err)
	}
	want = `UPDATE "orders" SET "status" = $1 WHERE ("tenant_id" = $2)`
	if len(fq3.execSQL) != 1 || fq3.execSQL[0] != want || len(fq3.execArgs[0]) != 2 || fq3.execArgs[0][1] != "t1" {
		t.Fatalf("ScopeWhere-only Update SQL 错误: %v args=%#v", fq3.execSQL, fq3.execArgs)
	}
}

func TestScopeWhereNilAndInvalidColumn(t *testing.T) {
	sql, args := buildTestSQL(t, database.NewQueryBuilder("orders").ScopeWhere("tenant_id", nil).Limit(1))
	if sql != `SELECT * FROM "orders" WHERE ("tenant_id" IS NULL) LIMIT 1` || len(args) != 0 {
		t.Fatalf("ScopeWhere nil 语义错误: %s %#v", sql, args)
	}
	if _, _, err := database.NewQueryBuilder("orders").ScopeWhere("bad-col", "t1").Limit(1).Build(); err == nil {
		t.Fatal("非法作用域列应报错")
	}
}

// N-02：无 WHERE 的写路径（Insert/InsertGetID/InsertAll/Upsert）使用 ScopeWhere
// 必须 fail-fast，不静默忽略也不执行 SQL。
func TestScopeWhereRejectedOnInsertAndUpsert(t *testing.T) {
	cases := []struct {
		name string
		call func(ctx context.Context, b *database.QueryBuilder) error
	}{
		{
			name: "Insert",
			call: func(ctx context.Context, b *database.QueryBuilder) error {
				_, err := b.Insert(ctx, map[string]any{"id": 1, "name": "a"})
				return err
			},
		},
		{
			name: "InsertGetID",
			call: func(ctx context.Context, b *database.QueryBuilder) error {
				_, err := b.InsertGetID(ctx, map[string]any{"id": 1, "name": "a"})
				return err
			},
		},
		{
			name: "InsertAll",
			call: func(ctx context.Context, b *database.QueryBuilder) error {
				_, err := b.InsertAll(ctx, []map[string]any{{"id": 1, "name": "a"}})
				return err
			},
		},
		{
			name: "Upsert",
			call: func(ctx context.Context, b *database.QueryBuilder) error {
				_, err := b.Upsert(ctx, map[string]any{"id": 1, "name": "a"}, []string{"id"}, []string{"name"})
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fq := &fakeQuerier{}
			b := database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1")
			b.SetQuerierForTest(fq)
			err := tc.call(contextBG(), b)
			if !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("%s + ScopeWhere 应返回 invalid_argument: %v", tc.name, err)
			}
			if !strings.Contains(err.Error(), "ScopeWhere") {
				t.Fatalf("%s 错误信息应提示 ScopeWhere: %v", tc.name, err)
			}
			if len(fq.execSQL) != 0 {
				t.Fatalf("%s + ScopeWhere 不得执行 SQL: %v", tc.name, fq.execSQL)
			}
		})
	}
}

// N-02：Upsert 的 ScopeWhere 列必须同时出现在 data 与 conflictCols 且值一致；
// 满足时将作用域列纳入 ON CONFLICT，不满足则 fail-fast。
func TestScopeWhereUpsertRequiresConflictAndData(t *testing.T) {
	fq := &fakeQuerier{}
	b := database.NewQueryBuilder("orders").ScopeWhere("orders.tenant_id", "t1")
	b.SetQuerierForTest(fq)
	if _, err := b.Upsert(contextBG(),
		map[string]any{"id": 1, "tenant_id": "t1", "name": "a"},
		[]string{"id", "tenant_id"}, []string{"name"}); err != nil {
		t.Fatalf("满足作用域列的 Upsert 应成功: %v", err)
	}
	wantSQL := `INSERT INTO "orders" ("id", "name", "tenant_id") VALUES ($1, $2, $3) ON CONFLICT ("id", "tenant_id") DO UPDATE SET "name" = $4`
	if len(fq.execSQL) != 1 || fq.execSQL[0] != wantSQL {
		t.Fatalf("Upsert SQL 不符:\n got: %v\nwant: %s", fq.execSQL, wantSQL)
	}
	if len(fq.execArgs[0]) != 4 || fq.execArgs[0][2] != "t1" || fq.execArgs[0][3] != "a" {
		t.Fatalf("Upsert 参数不符: %#v", fq.execArgs[0])
	}

	cases := []struct {
		name         string
		data         map[string]any
		conflictCols []string
	}{
		{
			name:         "missing-conflict",
			data:         map[string]any{"id": 1, "tenant_id": "t1", "name": "a"},
			conflictCols: []string{"id"},
		},
		{
			name:         "missing-data",
			data:         map[string]any{"id": 1, "name": "a"},
			conflictCols: []string{"id", "tenant_id"},
		},
		{
			name:         "value-mismatch",
			data:         map[string]any{"id": 1, "tenant_id": "t2", "name": "a"},
			conflictCols: []string{"id", "tenant_id"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fq := &fakeQuerier{}
			b := database.NewQueryBuilder("orders").ScopeWhere("tenant_id", "t1")
			b.SetQuerierForTest(fq)
			_, err := b.Upsert(contextBG(), tc.data, tc.conflictCols, []string{"name"})
			if !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("不满足作用域列的 Upsert 应返回 invalid_argument: %v", err)
			}
			if len(fq.execSQL) != 0 {
				t.Fatalf("被拒绝的 Upsert 不得执行 SQL: %v", fq.execSQL)
			}
		})
	}
}
