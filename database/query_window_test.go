package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestWindowExpressionsAndMixedSelectOrder(t *testing.T) {
	rn := database.NewWindow(database.WindowRowNumber, "").
		PartitionBy("dept").
		OrderBy("salary", database.Desc).
		As("rn")
	total := database.NewWindow(database.WindowSum, "amount").
		PartitionBy("dept").
		As("total")
	prev := database.NewWindow(database.WindowLag, "amount").
		Offset(2).
		OrderBy("id", database.Asc).
		As("prev")
	cnt := database.NewWindow(database.WindowCount, "").As("cnt")

	b := database.NewQueryBuilder("employee").
		SelectWindow(rn).
		Field("id").
		SelectWindow(total).
		SelectWindow(prev).
		SelectWindow(cnt).
		Where("active", true).
		NoLimit()
	sql, args, err := b.SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	want := `SELECT ROW_NUMBER() OVER (PARTITION BY "dept" ORDER BY "salary" DESC) AS "rn", "id", SUM("amount") OVER (PARTITION BY "dept") AS "total", LAG("amount", 2) OVER (ORDER BY "id" ASC) AS "prev", COUNT(*) OVER () AS "cnt" FROM "employee" WHERE ("active" = $1)`
	if sql != want || len(args) != 1 || args[0] != true {
		t.Fatalf("窗口表达式 SQL 不符:\n got: %s %#v\nwant: %s", sql, args, want)
	}
	// SelectWindow 快照：后续修改表达式不影响查询
	rn.As("changed")
	if again, _, _ := b.SQL(); again != want {
		t.Fatalf("WindowExpr 快照失败: %s", again)
	}
	// Clone 不影响原查询
	cp := b.Clone()
	cp.SelectWindow(database.NewWindow(database.WindowRank, "").OrderBy("id", database.Asc).As("rk"))
	if orig, _, _ := b.SQL(); orig != want {
		t.Fatalf("Clone 修改选列污染原查询: %s", orig)
	}
	if changed, _, _ := cp.SQL(); !strings.Contains(changed, `RANK() OVER (ORDER BY "id" ASC) AS "rk"`) {
		t.Fatalf("Clone 窗口表达式未生效: %s", changed)
	}
	// COUNT(col) 形式
	if wsql, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "id").As("c")).NoLimit().SQL(); err != nil || !strings.Contains(wsql, `COUNT("id") OVER () AS "c"`) {
		t.Fatalf("COUNT(col) 窗口不符: %s err=%v", wsql, err)
	}
}

func TestWindowExpressionValidationAndAggregateRejection(t *testing.T) {
	validSub := database.NewQueryBuilder("x").NoLimit()
	_ = validSub
	cases := []struct {
		name string
		fn   func() error
	}{
		{"bad-func", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowFunc(99), "")).Build()
			return err
		}},
		{"rank-with-col", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowRank, "id").As("r")).Build()
			return err
		}},
		{"sum-no-col", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowSum, "").As("s")).Build()
			return err
		}},
		{"bad-col", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowSum, "bad;col").As("s")).Build()
			return err
		}},
		{"offset-on-sum", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowSum, "a").Offset(2).As("s")).Build()
			return err
		}},
		{"negative-offset", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowLag, "a").Offset(-1).As("l")).Build()
			return err
		}},
		{"bad-direction", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowRowNumber, "").OrderBy("id", database.Direction("X")).As("r")).Build()
			return err
		}},
		{"missing-alias", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowRowNumber, "")).Build()
			return err
		}},
		{"nil-window", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(nil).Build()
			return err
		}},
		{"bad-alias", func() error {
			_, _, err := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowRowNumber, "").As("bad;alias")).Build()
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fn(); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("应返回 invalid_argument: %v", err)
			}
		})
	}
	// 窗口表达式与 Count/聚合不静默降级
	b := database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowRowNumber, "").As("rn")).NoLimit()
	if _, err := b.Count(context.Background()); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("窗口 Count 应拒绝: %v", err)
	}
	if _, err := database.Avg[float64](context.Background(), b, "amount"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("窗口 Aggregate 应拒绝: %v", err)
	}
}

func TestWindowFixedFrameSQLAndValidation(t *testing.T) {
	running := database.NewWindow(database.WindowSum, "amount").
		PartitionBy("dept").
		OrderBy("id", database.Asc).
		RowsBetween(database.WindowUnboundedPreceding(), database.WindowCurrentRow()).
		As("running")
	b := database.NewQueryBuilder("employee").
		Field("id").
		SelectWindow(running).
		Where("active", true).
		NoLimit()
	sql, args, err := b.SQL()
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	want := `SELECT "id", SUM("amount") OVER (PARTITION BY "dept" ORDER BY "id" ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS "running" FROM "employee" WHERE ("active" = $1)`
	if sql != want || len(args) != 1 || args[0] != true {
		t.Fatalf("ROWS frame SQL 不符:\n got: %s %#v\nwant: %s", sql, args, want)
	}
	// 快照：设置后修改原表达式不影响已加入查询
	running.RangeBetween(database.WindowCurrentRow(), database.WindowUnboundedFollowing())
	if again, _, _ := b.SQL(); again != want {
		t.Fatalf("frame 快照失败: %s", again)
	}

	rangeExpr := database.NewWindow(database.WindowAvg, "amount").
		OrderBy("id", database.Asc).
		RangeBetween(database.WindowPreceding(2), database.WindowFollowing(1)).
		As("avg")
	rsql, rargs, err := database.NewQueryBuilder("employee").SelectWindow(rangeExpr).NoLimit().SQL()
	if err != nil || rsql != `SELECT AVG("amount") OVER (ORDER BY "id" ASC RANGE BETWEEN 2 PRECEDING AND 1 FOLLOWING) AS "avg" FROM "employee"` || len(rargs) != 0 {
		t.Fatalf("RANGE frame SQL 不符: sql=%s args=%#v err=%v", rsql, rargs, err)
	}
	// 无 ORDER BY 的 ROWS frame 合法；无偏移 RANGE frame 合法
	countExpr := database.NewWindow(database.WindowCount, "").
		RowsBetween(database.WindowCurrentRow(), database.WindowUnboundedFollowing()).As("c")
	if got, _, err := database.NewQueryBuilder("t").SelectWindow(countExpr).NoLimit().SQL(); err != nil || !strings.Contains(got, `OVER (ROWS BETWEEN CURRENT ROW AND UNBOUNDED FOLLOWING) AS "c"`) {
		t.Fatalf("ROWS 无 ORDER BY frame 不符: %s err=%v", got, err)
	}
	rangeNoOffset := database.NewWindow(database.WindowCount, "").
		RangeBetween(database.WindowUnboundedPreceding(), database.WindowCurrentRow()).As("c")
	if _, _, err := database.NewQueryBuilder("t").SelectWindow(rangeNoOffset).NoLimit().SQL(); err != nil {
		t.Fatalf("无偏移 RANGE frame 应合法: %v", err)
	}
	// 再次调用覆盖前值
	overwrite := database.NewWindow(database.WindowCount, "").OrderBy("id", database.Asc).
		RowsBetween(database.WindowCurrentRow(), database.WindowCurrentRow()).
		RowsBetween(database.WindowUnboundedPreceding(), database.WindowCurrentRow()).As("c")
	if got, _, err := database.NewQueryBuilder("t").SelectWindow(overwrite).NoLimit().SQL(); err != nil || !strings.Contains(got, "UNBOUNDED PRECEDING AND CURRENT ROW") {
		t.Fatalf("frame 覆盖不符: %s err=%v", got, err)
	}

	// 非法 frame 边界与校验
	bad := []struct {
		name string
		fn   func() *database.QueryBuilder
	}{
		{"start-unbounded-following", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowUnboundedFollowing(), database.WindowCurrentRow()).As("c"))
		}},
		{"end-unbounded-preceding", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowCurrentRow(), database.WindowUnboundedPreceding()).As("c"))
		}},
		{"negative-offset", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowPreceding(-1), database.WindowCurrentRow()).As("c"))
		}},
		{"inverted-preceding", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowPreceding(1), database.WindowPreceding(5)).As("c"))
		}},
		{"inverted-following", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowFollowing(5), database.WindowFollowing(1)).As("c"))
		}},
		{"range-offset-no-order", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RangeBetween(database.WindowPreceding(1), database.WindowCurrentRow()).As("c"))
		}},
		{"range-offset-two-orders", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				OrderBy("a", database.Asc).OrderBy("b", database.Asc).
				RangeBetween(database.WindowPreceding(1), database.WindowCurrentRow()).As("c"))
		}},
		{"zero-bound", func() *database.QueryBuilder {
			return database.NewQueryBuilder("t").SelectWindow(database.NewWindow(database.WindowCount, "").
				RowsBetween(database.WindowFrameBound{}, database.WindowCurrentRow()).As("c"))
		}},
		{"nil-receiver", func() *database.QueryBuilder {
			var w *database.WindowExpr
			w = w.RowsBetween(database.WindowCurrentRow(), database.WindowCurrentRow())
			return database.NewQueryBuilder("t").SelectWindow(w.As("c"))
		}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.fn().Build(); !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("应返回 invalid_argument: %v", err)
			}
		})
	}
	// 已有错误粘滞
	badFn := database.NewWindow(database.WindowFunc(99), "")
	badFn.RowsBetween(database.WindowCurrentRow(), database.WindowCurrentRow())
	if _, _, err := database.NewQueryBuilder("t").SelectWindow(badFn).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("错误应粘滞: %v", err)
	}
}
