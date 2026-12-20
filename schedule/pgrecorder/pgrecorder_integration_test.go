//go:build integration

package pgrecorder_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/schedule"
	"github.com/baibanser/risego/v2/schedule/pgrecorder"
)

func TestRecorderPostgres(t *testing.T) {
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("未设置 RISEGO_TEST_PG_DSN，跳过 pgrecorder 集成测试")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Skipf("PG 不可用: %v", err)
	}
	defer pool.Close()
	db := database.New(pool)
	if err := pgrecorder.EnsureTable(ctx, db); err != nil {
		t.Fatalf("EnsureTable: %v", err)
	}
	task := "rec-" + time.Now().UTC().Format("20060102150405.000000")
	started := time.Now().UTC().Truncate(time.Millisecond)
	rec := pgrecorder.New(db)
	rec.Record(ctx, schedule.RunRecord{Task: task, StartedAt: started, Duration: 25 * time.Millisecond})
	rec.Record(ctx, schedule.RunRecord{Task: task, StartedAt: started, Err: errors.New("boom"), Skipped: true})
	rows, err := db.QueryRaw(ctx, `SELECT task, duration_ms, error, skipped FROM "rise_schedule_runs" WHERE task = $1 ORDER BY id`, task)
	if err != nil {
		t.Fatalf("查询: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("应写入 2 条记录，实际 %d", len(rows))
	}
	if rows[0]["duration_ms"] == nil || rows[1]["error"] != "boom" || rows[1]["skipped"] != true {
		t.Fatalf("记录内容不符: %#v", rows)
	}
}
