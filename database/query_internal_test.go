package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

type captureQuerier struct {
	sqls []string
	args [][]any
}

func (c *captureQuerier) Query(_ context.Context, sql string, args ...any) (Rows, error) {
	c.sqls = append(c.sqls, sql)
	c.args = append(c.args, args)
	return &oneInt64Rows{val: 2}, nil
}

func (c *captureQuerier) Exec(context.Context, string, ...any) (Result, error) {
	return nil, errors.New("unexpected Exec")
}

// oneInt64Rows 返回单行单列 int64 的 Rows 测试替身。
type oneInt64Rows struct {
	val  int64
	done bool
}

func (r *oneInt64Rows) Next() bool {
	if r.done {
		return false
	}
	r.done = true
	return true
}

func (r *oneInt64Rows) Scan(dest ...any) error {
	if len(dest) != 1 {
		return errors.New("bad dest")
	}
	p, ok := dest[0].(*int64)
	if !ok {
		return errors.New("bad dest")
	}
	*p = r.val
	return nil
}

func (r *oneInt64Rows) Err() error             { return nil }
func (r *oneInt64Rows) Close()                 {}
func (r *oneInt64Rows) Columns() []string      { return []string{"count"} }
func (r *oneInt64Rows) Values() ([]any, error) { return []any{r.val}, nil }

// 回归 B-01：limitOne 必须由 renderSelect 按 LIMIT → 锁定子句顺序渲染，
// 不得生成 "... FOR UPDATE LIMIT 1" 非法 SQL。
func TestLimitOneRendersLimitBeforeLockClause(t *testing.T) {
	cases := []struct {
		name  string
		build func() *QueryBuilder
		want  string
	}{
		{
			name:  "for-update",
			build: func() *QueryBuilder { return NewQueryBuilder("user").Where("id", 1).ForUpdate() },
			want:  `FOR UPDATE`,
		},
		{
			name:  "for-share",
			build: func() *QueryBuilder { return NewQueryBuilder("user").Where("id", 1).ForShare() },
			want:  `FOR SHARE`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sql, args, err := tc.build().limitOne()
			if err != nil {
				t.Fatalf("limitOne: %v", err)
			}
			wantSuffix := ` LIMIT 1 ` + tc.want
			if !strings.HasSuffix(sql, wantSuffix) {
				t.Fatalf("SQL 应以 %q 结尾（LIMIT 在锁子句之前）: %s", wantSuffix, sql)
			}
			if strings.Contains(sql, tc.want+" LIMIT") {
				t.Fatalf("SQL 不得出现锁子句在 LIMIT 之前: %s", sql)
			}
			if strings.Contains(sql, "LIMIT 0") || strings.Count(sql, "LIMIT") != 1 {
				t.Fatalf("SQL 应恰有一个 LIMIT 1: %s", sql)
			}
			if len(args) != 1 || args[0] != 1 {
				t.Fatalf("args 异常: %#v", args)
			}
		})
	}

	// ForUpdate + Page：limitOne 必须清除历史分页状态后再渲染 LIMIT 1。
	qb := NewQueryBuilder("user").Page(2, 10).ForUpdate()
	sql, _, err := qb.limitOne()
	if err != nil {
		t.Fatalf("limitOne: %v", err)
	}
	if !strings.HasSuffix(sql, ` LIMIT 1 FOR UPDATE`) || strings.Contains(sql, "OFFSET") {
		t.Fatalf("limitOne 应清除分页并只保留 LIMIT 1: %s", sql)
	}
	// 不污染原 Builder：其历史分页仍保留。
	if orig, _, err := qb.SQL(); err != nil || !strings.Contains(orig, "LIMIT 10 OFFSET 10") {
		t.Fatalf("limitOne 不应修改原 Builder: %s %v", orig, err)
	}
}

// 回归 B-05：Count 对 Distinct/GroupBy/Having 使用子查询包裹并可正确计数，
// 普通查询保持原有 count(*) SQL 形态与占位符顺序。
func TestCountAdvancedSubquery(t *testing.T) {
	ctx := context.Background()

	cq := &captureQuerier{}
	b := NewQueryBuilder("user").
		Distinct("status").
		Where("tenant_id", 7).
		GroupBy("status").
		Having("total", 1).
		OrderBy("status", Asc).
		ForUpdate()
	b.SetQuerierForTest(cq)
	n, err := b.Count(ctx)
	if err != nil || n != 2 {
		t.Fatalf("Count = %d, %v; want 2", n, err)
	}
	if len(cq.sqls) != 1 {
		t.Fatalf("期望 1 条 SQL，实际 %d", len(cq.sqls))
	}
	sql := cq.sqls[0]
	wantPrefix := `SELECT count(*) FROM (SELECT DISTINCT ON ("status") "status" FROM "user" WHERE ("tenant_id" = $1) GROUP BY "status" HAVING `
	if !strings.HasPrefix(sql, wantPrefix) {
		t.Fatalf("子查询 Count SQL 形态不符: %s", sql)
	}
	if !strings.HasSuffix(sql, `) AS "_risego_count"`) {
		t.Fatalf("子查询 Count 缺少外层别名: %s", sql)
	}
	for _, unwanted := range []string{"ORDER BY", "LIMIT", "OFFSET", "FOR UPDATE"} {
		if strings.Contains(sql, unwanted) {
			t.Fatalf("计数子查询不应包含 %s: %s", unwanted, sql)
		}
	}
	if len(cq.args[0]) != 2 || cq.args[0][0] != 7 || cq.args[0][1] != 1 {
		t.Fatalf("参数顺序/值异常: %#v", cq.args[0])
	}

	// 单独 Distinct / GroupBy 也走子查询。
	for name, qb := range map[string]*QueryBuilder{
		"distinct": NewQueryBuilder("user").Distinct("status"),
		"group":    NewQueryBuilder("user").GroupBy("status"),
		"having":   NewQueryBuilder("user").Having("x", 1),
	} {
		q := &captureQuerier{}
		qb.SetQuerierForTest(q)
		if _, err := qb.Count(ctx); err != nil {
			t.Fatalf("%s Count: %v", name, err)
		}
		if len(q.sqls) != 1 || !strings.HasPrefix(q.sqls[0], "SELECT count(*) FROM (") {
			t.Fatalf("%s 应走子查询: %v", name, q.sqls)
		}
	}

	// 普通查询保持原 SQL 形态。
	plain := &captureQuerier{}
	pb := NewQueryBuilder("user").Alias("u").Where("id", 3)
	pb.SetQuerierForTest(plain)
	if _, err := pb.Count(ctx); err != nil {
		t.Fatalf("普通 Count: %v", err)
	}
	if got := plain.sqls[0]; got != `SELECT count(*) FROM "user" AS "u" WHERE ("id" = $1)` {
		t.Fatalf("普通 Count SQL 不应变化: %s", got)
	}
}

// 回归 P-01：sqlOp 分类与 noop tracer 快路径（不 recording 时仍返回可用 span）。
func TestSQLOpAndNoopSpanFastPath(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":                 "select",
		"  WITH x AS (SELECT 1) ":  "select",
		"(SELECT 1)":               "select",
		"INSERT INTO t VALUES (1)": "insert",
		"UPDATE t SET a=1":         "update",
		"DELETE FROM t":            "delete",
		"":                         "other",
		"  ":                       "other",
		"VACUUM":                   "other",
		"WITH ins AS (INSERT INTO t VALUES (1) RETURNING id) SELECT count(*) FROM ins":  "insert",
		"WITH moved AS (DELETE FROM a RETURNING id) INSERT INTO b SELECT id FROM moved": "insert",
		"WITH locked AS (SELECT id FROM a FOR UPDATE) UPDATE a SET x = 1":               "update",
	}
	for sql, want := range cases {
		if got := sqlOp(sql); got != want {
			t.Fatalf("sqlOp(%q) = %q, want %q", sql, got, want)
		}
	}
	ctx, span := startDBSpan(context.Background(), "query", "user", "SELECT * FROM user")
	if span.IsRecording() {
		t.Fatal("默认 noop TracerProvider 下 span 不应 recording")
	}
	if ctx == nil {
		t.Fatal("startDBSpan 不应返回 nil ctx")
	}
	span.End()
}

// 回归 B-10：Value 普通查询保留 OrderBy；DISTINCT 时清空排序避免 PG 非法 SQL。
func TestValuePreservesOrderUnlessDistinct(t *testing.T) {
	ctx := context.Background()
	cq := &captureQuerier{}
	b := NewQueryBuilder("user").OrderBy("created_at", Desc)
	b.SetQuerierForTest(cq)
	if _, err := b.Value(ctx, "id"); err != nil {
		t.Fatalf("Value: %v", err)
	}
	if got := cq.sqls[0]; !strings.Contains(got, `ORDER BY "created_at" DESC`) || !strings.HasSuffix(got, "LIMIT 1") {
		t.Fatalf("普通查询 Value 应保留 OrderBy: %s", got)
	}

	cq2 := &captureQuerier{}
	d := NewQueryBuilder("user").Distinct("status").OrderBy("created_at", Desc)
	d.SetQuerierForTest(cq2)
	if _, err := d.Value(ctx, "id"); err != nil {
		t.Fatalf("Distinct Value: %v", err)
	}
	if got := cq2.sqls[0]; strings.Contains(got, "ORDER BY") {
		t.Fatalf("DISTINCT 下 Value 不得生成非法 ORDER BY: %s", got)
	}
}

// 回归 B-15：Insert/InsertGetID 空数据返回 invalid_argument 且不执行 SQL。
func TestInsertEmptyDataRejected(t *testing.T) {
	for name, fn := range map[string]func(context.Context, map[string]any) (int64, error){
		"insert":        NewQueryBuilder("user").Insert,
		"insert-get-id": NewQueryBuilder("user").InsertGetID,
	} {
		cq := &captureQuerier{}
		b := NewQueryBuilder("user")
		b.SetQuerierForTest(cq)
		var err error
		if name == "insert" {
			_, err = b.Insert(context.Background(), nil)
		} else {
			_, err = b.InsertGetID(context.Background(), map[string]any{})
		}
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("%s 空数据应返回 invalid_argument: %v", name, err)
		}
		if len(cq.sqls) != 0 {
			t.Fatalf("%s 空数据不应执行 SQL: %v", name, cq.sqls)
		}
		_ = fn
	}
}

func TestStrictQueryLimitPropagatesToTxTable(t *testing.T) {
	// 零值即严格（ADR-086）。
	tx := &Tx{}
	if _, _, err := tx.Table("user").Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Tx.Table 默认应严格范围模式: %v", err)
	}
	if _, _, err := tx.Table("user").Limit(1).Build(); err != nil {
		t.Fatalf("Tx 显式 Limit 应放行: %v", err)
	}
	// 逃生口状态同样透传到 Tx.Table（只恢复 LIMIT 0）。
	relaxed := &Tx{allowMissingRange: true}
	sql, _, err := relaxed.Table("user").Build()
	if err != nil || !strings.Contains(sql, "LIMIT 0") {
		t.Fatalf("Tx.Table 应继承逃生口状态并渲染 LIMIT 0: %v %s", err, sql)
	}
}
