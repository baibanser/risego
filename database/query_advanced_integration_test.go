//go:build integration

package database_test

import (
	"testing"

	"github.com/baibanser/risego/v2/database"
)

// R-13/ADR-045：真实 PostgreSQL 验证子查询条件、非递归 CTE、窗口表达式与 UNION/UNION ALL。
func TestAdvancedQueryPostgresIntegration(t *testing.T) {
	ctx, db := txDBWithOptions(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "adv_emp"`,
		`CREATE TABLE "adv_emp" (id INT PRIMARY KEY, dept TEXT NOT NULL, salary INT NOT NULL, active BOOLEAN NOT NULL)`,
		`INSERT INTO "adv_emp" (id, dept, salary, active) VALUES
			(1, 'eng', 100, true), (2, 'eng', 200, true), (3, 'ops', 150, true), (4, 'ops', 50, false)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("初始化: %v", err)
		}
	}

	// 窗口表达式 + CTE + 子查询过滤
	ranked := database.NewQueryBuilder("adv_emp").
		Field("id", "dept", "salary").
		SelectWindow(database.NewWindow(database.WindowRowNumber, "").
			PartitionBy("dept").OrderBy("salary", database.Desc).As("rn")).
		Where("active", true).
		NoLimit()
	rows, err := db.Table("ranked").
		With("ranked", ranked).
		Field("id", "dept", "salary", "rn").
		WhereInSubquery("id", database.NewQueryBuilder("adv_emp").
			Field("id").Where("salary", 100).NoLimit()).
		NoLimit().
		Get(ctx)
	if err != nil {
		t.Fatalf("CTE+窗口+子查询查询: %v", err)
	}
	if len(rows) != 1 || rows[0]["id"] != int32(1) && rows[0]["id"] != int64(1) {
		t.Fatalf("CTE+窗口+子查询结果不符: %#v", rows)
	}
	// 排名第 1 的 active 员工应为每个部门最高薪资（id=1,3）
	all, err := db.Table("ranked").
		With("ranked", ranked).
		Field("id", "rn").
		Where("rn", 1).
		OrderBy("id", database.Asc).
		NoLimit().
		Get(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("窗口排名结果不符: %#v err=%v", all, err)
	}

	// 关联 EXISTS 子查询：eng 部门中 id 对应的同薪资=200 记录存在 → id=2
	existsRows, err := db.Table("adv_emp").
		Alias("e1").
		Field("e1.id").
		Where("e1.dept", "eng").
		WhereExists(database.NewQueryBuilder("adv_emp").
			Alias("e2").
			WhereColumn("e2.id", "=", "e1.id").
			Where("e2.salary", 200).
			NoLimit()).
		NoLimit().
		Get(ctx)
	if err != nil || len(existsRows) != 1 || (existsRows[0]["id"] != int32(2) && existsRows[0]["id"] != int64(2)) {
		t.Fatalf("关联 EXISTS 结果不符: %#v err=%v", existsRows, err)
	}

	// UNION ALL + 顶层排序/限制
	eng := db.Table("adv_emp").Field("id", "dept").Where("dept", "eng").NoLimit()
	ops := db.Table("adv_emp").Field("id", "dept").Where("dept", "ops").NoLimit()
	unionRows, err := eng.UnionAll(ops).OrderBy("id", database.Asc).NoLimit().Get(ctx)
	if err != nil || len(unionRows) != 4 {
		t.Fatalf("UNION ALL 结果不符: %#v err=%v", unionRows, err)
	}
	if unionRows[0]["id"] != int32(1) && unionRows[0]["id"] != int64(1) {
		t.Fatalf("UNION ALL 排序不符: %#v", unionRows)
	}

	// 写路径 WHERE 中带子查询，占位符连续
	sub := database.NewQueryBuilder("adv_emp").Field("id").Where("salary", 50).NoLimit()
	if _, err := db.Table("adv_emp").
		WhereInSubquery("id", sub).
		Update(ctx, map[string]any{"active": false}); err != nil {
		t.Fatalf("Update with subquery: %v", err)
	}
	var cnt int64
	r, err := db.QueryObserved(ctx, "adv_emp", `SELECT count(*) FROM "adv_emp" WHERE id = 4 AND active = false`)
	if err != nil {
		t.Fatalf("count query: %v", err)
	}
	defer r.Close()
	if r.Next() {
		if err := r.Scan(&cnt); err != nil || cnt != 1 {
			t.Fatalf("Update with subquery 结果不符: cnt=%d err=%v", cnt, err)
		}
	}
}

// R-13/ADR-047：真实 PostgreSQL 执行 ROWS/RANGE 窗口 frame。
func TestWindowFramePostgresIntegration(t *testing.T) {
	ctx, db := txDBWithOptions(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "adv_frame"`,
		`CREATE TABLE "adv_frame" (id INT PRIMARY KEY, dept TEXT NOT NULL, salary INT NOT NULL)`,
		`INSERT INTO "adv_frame" (id, dept, salary) VALUES (1, 'eng', 100), (2, 'eng', 200), (3, 'ops', 150)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("DDL: %v", err)
		}
	}
	rows, err := db.Table("adv_frame").
		Field("id", "dept").
		SelectWindow(database.NewWindow(database.WindowSum, "salary").
			PartitionBy("dept").OrderBy("id", database.Asc).
			RowsBetween(database.WindowUnboundedPreceding(), database.WindowCurrentRow()).
			As("running")).
		OrderBy("id", database.Asc).
		NoLimit().
		Get(ctx)
	if err != nil || len(rows) != 3 {
		t.Fatalf("ROWS frame 查询: %#v err=%v", rows, err)
	}
	wantRunning := []int64{100, 300, 150}
	for i, row := range rows {
		if got := toInt64Test(row["running"]); got != wantRunning[i] {
			t.Fatalf("ROWS frame 第 %d 行 running=%v want %d (rows=%#v)", i, row["running"], wantRunning[i], rows)
		}
	}
	rangeRows, err := db.Table("adv_frame").
		Field("id").
		SelectWindow(database.NewWindow(database.WindowSum, "salary").
			PartitionBy("dept").OrderBy("salary", database.Asc).
			RangeBetween(database.WindowUnboundedPreceding(), database.WindowCurrentRow()).
			As("running_range")).
		OrderBy("id", database.Asc).
		NoLimit().
		Get(ctx)
	if err != nil || len(rangeRows) != 3 {
		t.Fatalf("RANGE frame 查询: %#v err=%v", rangeRows, err)
	}
	if toInt64Test(rangeRows[0]["running_range"]) != 100 || toInt64Test(rangeRows[1]["running_range"]) != 300 || toInt64Test(rangeRows[2]["running_range"]) != 150 {
		t.Fatalf("RANGE frame 结果不符: %#v", rangeRows)
	}
	// 执行期类型不匹配（varchar ORDER BY + RANGE offset）应返回错误而非 panic
	if _, err := db.Raw(ctx, `INSERT INTO "adv_frame" (id, dept, salary) VALUES (4, 'sales', 120)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := db.Table("adv_frame").
		SelectWindow(database.NewWindow(database.WindowSum, "salary").
			OrderBy("dept", database.Asc).
			RangeBetween(database.WindowPreceding(1), database.WindowCurrentRow()).
			As("bad_range")).
		NoLimit().Get(ctx); err == nil {
		t.Fatal("RANGE 数值偏移 + 文本排序列应在执行期报错")
	}
}

func toInt64Test(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case int:
		return int64(x)
	}
	return -1
}
