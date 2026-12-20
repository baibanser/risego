//go:build integration

package orm_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type pg18Rec struct {
	ID       int64          `db:"id"`
	UID      string         `db:"uid"`
	Meta     map[string]any `db:"meta"`
	Tags     []string       `db:"tags"`
	Nums     []int32        `db:"nums"`
	Mood     string         `db:"mood"`
	Amount   string         `db:"amount"`
	Day      time.Time      `db:"day"`
	At       time.Time      `db:"at"`
	NullText *string        `db:"nullable_text"`
	NullInt  *int64         `db:"nullable_int"`
	NullTime *time.Time     `db:"nullable_time"`
}

func (pg18Rec) TableName() string { return "pg18_orm_rec" }

// RG20-034：ORM Create/Find/Save 路径在真实 PostgreSQL 上验证 UUID、JSONB、
// 文本/整数数组、枚举、NUMERIC(38,18) 精度、DATE/TIMESTAMPTZ 与 NULL 往返。
func TestORMPG18TypeRoundTrip(t *testing.T) {
	ctx, db := openTestDB(t)
	t.Logf("PostgreSQL server_version=%s", pg18Version(ctx, db))
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "pg18_orm_rec"`,
		`DROP TYPE IF EXISTS pg18_orm_mood`,
		`CREATE TYPE pg18_orm_mood AS ENUM ('happy', 'sad')`,
		`CREATE TABLE "pg18_orm_rec" (
  id BIGSERIAL PRIMARY KEY,
  uid UUID NOT NULL,
  meta JSONB,
  tags TEXT[] NOT NULL,
  nums INTEGER[] NOT NULL,
  mood pg18_orm_mood NOT NULL,
  amount NUMERIC(38,18) NOT NULL,
  day DATE NOT NULL,
  at TIMESTAMPTZ NOT NULL,
  nullable_text TEXT,
  nullable_int BIGINT,
  nullable_time TIMESTAMPTZ
)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("DDL 失败: %v\n%s", err, ddl)
		}
	}
	repo := orm.New[pg18Rec](db)
	at := time.Date(2026, 12, 20, 20, 34, 56, 123456000, time.UTC)
	rec := &pg18Rec{
		UID:    "11111111-2222-3333-4444-555555555555",
		Meta:   map[string]any{"k": "v", "flag": true, "nested": map[string]any{"x": float64(1)}},
		Tags:   []string{"a", "b,c", "中文"},
		Nums:   []int32{1, -2, 3},
		Mood:   "happy",
		Amount: "123456789012345678.123456789012345678",
		Day:    time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
		At:     at,
	}
	if err := repo.Create(ctx, rec); err != nil {
		t.Fatalf("ORM Create 类型写入失败: %v", err)
	}
	if rec.ID <= 0 {
		t.Fatalf("ORM Create 未回填 ID: %+v", rec)
	}
	got, err := repo.Find(ctx, rec.ID)
	if err != nil {
		t.Fatalf("ORM Find 类型读取失败: %v", err)
	}
	if got.UID != rec.UID || got.Mood != "happy" || got.Amount != rec.Amount {
		t.Fatalf("ORM UUID/ENUM/NUMERIC 不符: %+v", got)
	}
	if got.Meta["k"] != "v" || got.Meta["flag"] != true {
		t.Fatalf("ORM JSONB 不符: %#v", got.Meta)
	}
	if len(got.Tags) != 3 || got.Tags[0] != "a" || got.Tags[1] != "b,c" || got.Tags[2] != "中文" {
		t.Fatalf("ORM TEXT[] 不符: %#v", got.Tags)
	}
	if len(got.Nums) != 3 || got.Nums[0] != 1 || got.Nums[1] != -2 || got.Nums[2] != 3 {
		t.Fatalf("ORM INTEGER[] 不符: %#v", got.Nums)
	}
	if got.Day.UTC().Format("2006-01-02") != "2026-12-20" || !got.At.UTC().Equal(at) {
		t.Fatalf("ORM DATE/TIMESTAMPTZ 不符: day=%v at=%v", got.Day, got.At.UTC())
	}
	if got.NullText != nil || got.NullInt != nil || got.NullTime != nil {
		t.Fatalf("ORM NULL 列应为 nil: %+v", got)
	}

	// Save 更新全部可空/数组/枚举/精度字段并写入非 NULL 值。
	hello := "hello"
	num := int64(42)
	nt := time.Date(2026, 12, 20, 12, 34, 56, 654321000, time.UTC)
	got.Meta = map[string]any{"u": true}
	got.Tags = []string{}
	got.Nums = []int32{9}
	got.Mood = "sad"
	got.Amount = "-123456789012345678.000000000000000001"
	got.NullText = &hello
	got.NullInt = &num
	got.NullTime = &nt
	if err := repo.Save(ctx, got); err != nil {
		t.Fatalf("ORM Save 更新失败: %v", err)
	}
	updated, err := repo.Find(ctx, rec.ID)
	if err != nil {
		t.Fatalf("ORM Find 更新后失败: %v", err)
	}
	if updated.Meta["u"] != true || updated.Tags == nil || len(updated.Tags) != 0 || len(updated.Nums) != 1 || updated.Nums[0] != 9 ||
		updated.Mood != "sad" || updated.Amount != "-123456789012345678.000000000000000001" {
		t.Fatalf("ORM Save 后数组/枚举/精度/NULL 不符: %+v", updated)
	}
	if updated.NullText == nil || *updated.NullText != "hello" || updated.NullInt == nil || *updated.NullInt != 42 ||
		updated.NullTime == nil || !updated.NullTime.UTC().Equal(nt) {
		t.Fatalf("ORM Save 后可空列值不符: %+v", updated)
	}

	// 再次 Save 置空可空列应写回 NULL；空数组保持非 nil 空切片。
	updated.NullText, updated.NullInt, updated.NullTime = nil, nil, nil
	updated.Tags = []string{}
	if err := repo.Save(ctx, updated); err != nil {
		t.Fatalf("ORM Save 清空可空列失败: %v", err)
	}
	cleared, err := repo.Find(ctx, rec.ID)
	if err != nil || cleared.NullText != nil || cleared.NullInt != nil || cleared.NullTime != nil || cleared.Tags == nil || len(cleared.Tags) != 0 {
		t.Fatalf("ORM Save 清空 NULL 后读回不符: %+v err=%v", cleared, err)
	}
}

func pg18Version(ctx context.Context, db *database.DB) string {
	rows, err := db.Query(ctx, `SELECT current_setting('server_version')`)
	if err != nil {
		return "unknown"
	}
	defer rows.Close()
	if !rows.Next() {
		return "unknown"
	}
	var v string
	if err := rows.Scan(&v); err != nil {
		return "unknown"
	}
	return v
}
