package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/metrics"
)

// P2-04：InsertAll 空 map / 行键不一致返回 invalid_argument 且不产生部分写入。
func TestInsertAllValidation(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/ins.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "ins_t" (id INTEGER PRIMARY KEY, a TEXT, b TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("ins_t").InsertAll(ctx, []map[string]any{{}}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空行 map 应 invalid_argument（不得除零 panic）: %v", err)
	}
	_, err = db.Table("ins_t").InsertAll(ctx, []map[string]any{
		{"a": "1", "b": "2"},
		{"a": "3"},
	})
	if !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("行键不一致应 invalid_argument: %v", err)
	}
	if n, err := db.Table("ins_t").Count(ctx); err != nil || n != 0 {
		t.Fatalf("校验失败不应有部分写入: n=%d err=%v", n, err)
	}
}

// P2-05：First/Value/DB.Query/Exec 统一返回 *errs.Error 错误模型。
func TestQueryErrorModelNormalized(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/err.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	check := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s 应返回错误", name)
		}
		var ee *errs.Error
		if !errors.As(err, &ee) {
			t.Fatalf("%s 应返回 *errs.Error，实际 %T: %v", name, err, err)
		}
	}
	_, err = db.Table("missing_t").NoLimit().Get(ctx)
	check("Get", err)
	_, err = db.Table("missing_t").First(ctx)
	check("First", err)
	_, err = db.Table("missing_t").Value(ctx, "id")
	check("Value", err)
	_, err = db.Query(ctx, `SELECT * FROM "missing_t"`)
	check("DB.Query", err)
	_, err = db.Exec(ctx, `INSERT INTO "missing_t" (id) VALUES (1)`)
	check("DB.Exec", err)
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, e := tx.Query(ctx, `SELECT * FROM "missing_t"`)
		check("Tx.Query", e)
		_, e = tx.Exec(ctx, `UPDATE "missing_t" SET id = 1`)
		check("Tx.Exec", e)
		return e
	})
	check("Transaction", err)
}

// P2-06 / 慢查询阈值：InsertGetID 纳入观测；慢 SQL 指标使用配置阈值而非固定 200ms。
func TestInsertGetIDObservedAndSlowThreshold(t *testing.T) {
	m := metrics.New()
	db, err := sqlite.Open(t.TempDir()+"/obs.db",
		database.WithMetrics(m), database.WithSlowQueryThreshold(time.Nanosecond))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "id_t" (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	if id, err := db.Table("id_t").InsertGetID(ctx, map[string]any{"name": "a"}); err != nil || id == 0 {
		t.Fatalf("InsertGetID: id=%d err=%v", id, err)
	}
	mfs, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	var haveDur, slowCounted bool
	for _, mf := range mfs {
		if mf.GetName() == metrics.MetricDBQueryDuration && len(mf.GetMetric()) > 0 {
			haveDur = true
		}
		if mf.GetName() == metrics.MetricDBSlow {
			for _, met := range mf.GetMetric() {
				if met.GetCounter().GetValue() > 0 {
					slowCounted = true
				}
			}
		}
	}
	if !haveDur {
		t.Fatal("InsertGetID 应产生 db_query_duration 指标")
	}
	if !slowCounted {
		t.Fatal("配置 1ns 慢查询阈值后慢 SQL 指标应累加（不得硬编码 200ms）")
	}
}

// P3-1 / P3-7：WithRetry attempts<=0 报 invalid_argument。
func TestWithRetryInvalidAttempts(t *testing.T) {
	db, _ := sqlite.Open(t.TempDir() + "/r.db")
	defer db.Close()
	for _, n := range []int{0, -1} {
		err := db.WithRetry(context.Background(), n, func(ctx context.Context) error { return nil })
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("WithRetry(%d) 应 invalid_argument: %v", n, err)
		}
	}
}
