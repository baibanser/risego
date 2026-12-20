//go:build integration

// decimal codec 集成测试：NUMERIC 列 ↔ decimal.Decimal round-trip（v1.1.2）。
package decimal_test

import (
	"context"
	"os"
	"testing"

	"github.com/baibanser/risego/v2/database"
	decimalpg "github.com/baibanser/risego/v2/database/decimal"
	"github.com/shopspring/decimal"
)

func pgDSN(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("本地无 RISEGO_TEST_PG_DSN（CI 由 integration job 注入）")
	}
	pool, err := database.Open(ctx, database.Options{DSN: dsn, AfterConnect: decimalpg.Register})
	if err != nil {
		t.Skipf("PG 不可用: %v", err)
	}
	return ctx, database.New(pool)
}

func TestDecimalRoundTrip(t *testing.T) {
	ctx, db := pgDSN(t)
	if _, err := db.Raw(ctx, `CREATE TABLE IF NOT EXISTS dec_test (
  id BIGSERIAL PRIMARY KEY, amount NUMERIC(10,2) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.Raw(cctx, `DROP TABLE IF EXISTS dec_test`)
	})

	// 经 codec 写入（decimal.Decimal 直接作参数）
	want := decimal.NewFromFloat(123.45)
	if _, err := db.Raw(ctx, `INSERT INTO dec_test (amount) VALUES ($1) RETURNING id`, want); err != nil {
		t.Fatalf("插入 decimal: %v", err)
	}

	// 经 codec 读回（rows.Values() 返回 decimal.Decimal）
	rows, err := db.QueryRaw(ctx, `SELECT amount FROM dec_test ORDER BY id DESC LIMIT 1`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("无数据")
	}
	got, ok := rows[0]["amount"].(decimal.Decimal)
	if !ok {
		t.Fatalf("应返回 decimal.Decimal，实际 %T", rows[0]["amount"])
	}
	if !got.Equal(want) {
		t.Fatalf("round-trip 不等: got=%s want=%s", got, want)
	}
}
