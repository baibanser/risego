//go:build integration

package orm_test

import (
	"testing"
	"time"

	"github.com/baibanser/risego/v2/orm"
)

type pgTypeModel struct {
	ID        int64     `db:"id"`
	Small     int       `db:"small"`
	Normal    int       `db:"normal"`
	Big       int64     `db:"big"`
	CreatedAt time.Time `db:"created_at"`
}

func (pgTypeModel) TableName() string { return "orm_pg_types" }

// R-01：真实 PostgreSQL 上 SMALLINT/INTEGER/BIGINT 映射到 Go int/int64。
func TestORMPGTypeMatrixIntegers(t *testing.T) {
	ctx, db := openTestDB(t)
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "orm_pg_types"`,
		`CREATE TABLE "orm_pg_types" (
  id BIGSERIAL PRIMARY KEY,
  small SMALLINT NOT NULL,
  normal INTEGER NOT NULL,
  big BIGINT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`,
		`INSERT INTO "orm_pg_types" (small, normal, big) VALUES (7, 70000, 9000000000)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("建表/插入失败: %v", err)
		}
	}
	got, err := orm.New[pgTypeModel](db).Find(ctx, 1)
	if err != nil {
		t.Fatalf("R-01 PostgreSQL 整数映射失败: %v", err)
	}
	if got == nil || got.Small != 7 || got.Normal != 70000 || got.Big != 9000000000 {
		t.Fatalf("整数映射结果不符: %+v", got)
	}
	if got.CreatedAt.IsZero() {
		t.Fatalf("created_at 未映射: %+v", got)
	}
}
