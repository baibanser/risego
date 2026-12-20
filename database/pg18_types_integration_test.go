//go:build integration

package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

// pg18TypeRow 覆盖 RG20-034 要求的 PostgreSQL 类型：UUID、JSONB、数组、
// 时间（DATE/TIMESTAMPTZ）、NUMERIC(38,18) 精度、枚举与 NULL。
type pg18TypeRow struct {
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

func pg18ServerVersion(ctx context.Context, db *database.DB) string {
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

func TestPG18TypeRoundTripRawAndBuilder(t *testing.T) {
	ctx, db := openTestDB(t)
	t.Logf("PostgreSQL server_version=%s", pg18ServerVersion(ctx, db))
	for _, ddl := range []string{
		`DROP TABLE IF EXISTS "pg18_types"`,
		`DROP TYPE IF EXISTS pg18_mood`,
		`CREATE TYPE pg18_mood AS ENUM ('happy', 'sad')`,
		`CREATE TABLE "pg18_types" (
  id BIGSERIAL PRIMARY KEY,
  uid UUID NOT NULL,
  meta JSONB,
  tags TEXT[] NOT NULL DEFAULT '{}',
  nums INTEGER[] NOT NULL DEFAULT '{}',
  mood pg18_mood NOT NULL,
  amount NUMERIC(38,18) NOT NULL,
  day DATE NOT NULL,
  at TIMESTAMPTZ NOT NULL,
  nullable_text TEXT,
  nullable_int BIGINT,
  nullable_time TIMESTAMPTZ
)`,
		`INSERT INTO "pg18_types" (id, uid, meta, tags, nums, mood, amount, day, at, nullable_text, nullable_int, nullable_time)
VALUES (1, '11111111-2222-3333-4444-555555555555',
        '{"k":"v","nested":{"x":1},"flag":true}'::jsonb,
        ARRAY['a','b,c','中文'], ARRAY[1,2,3], 'happy',
        123456789012345678.123456789012345678, DATE '2026-12-20',
        TIMESTAMPTZ '2026-12-20 20:34:56.123456+00', NULL, NULL, NULL),
       (2, 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee', NULL, ARRAY[]::text[], ARRAY[0], 'sad',
        -0.000000000000000001, DATE '2026-12-21',
        TIMESTAMPTZ '2026-12-20 20:34:56.654321+08', 'hello', 42,
        TIMESTAMPTZ '2026-12-20 12:34:56.123456+00')`,
		`SELECT setval(pg_get_serial_sequence('pg18_types', 'id'), 100, true)`,
	} {
		if _, err := db.Raw(ctx, ddl); err != nil {
			t.Fatalf("DDL/seed 失败: %v\n%s", err, ddl)
		}
	}

	const selectAll = `SELECT id, uid, meta, tags, nums, mood, amount, day, at, nullable_text, nullable_int, nullable_time FROM "pg18_types" ORDER BY id`
	rows, err := database.QueryAs[pg18TypeRow](ctx, db, selectAll)
	if err != nil {
		t.Fatalf("QueryAs 类型矩阵读取失败: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("行数=%d want=2", len(rows))
	}
	r1 := rows[0]
	if r1.ID != 1 || r1.UID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("UUID/ID 映射不符: %+v", r1)
	}
	if r1.Meta["k"] != "v" || r1.Meta["flag"] != true {
		t.Fatalf("JSONB 映射不符: %#v", r1.Meta)
	}
	if nested, ok := r1.Meta["nested"].(map[string]any); !ok || nested["x"] != float64(1) {
		t.Fatalf("JSONB 嵌套映射不符: %#v", r1.Meta["nested"])
	}
	if len(r1.Tags) != 3 || r1.Tags[0] != "a" || r1.Tags[1] != "b,c" || r1.Tags[2] != "中文" {
		t.Fatalf("TEXT[] 映射不符: %#v", r1.Tags)
	}
	if len(r1.Nums) != 3 || r1.Nums[0] != 1 || r1.Nums[1] != 2 || r1.Nums[2] != 3 {
		t.Fatalf("INTEGER[] 映射不符: %#v", r1.Nums)
	}
	if r1.Mood != "happy" {
		t.Fatalf("ENUM 映射不符: %q", r1.Mood)
	}
	if r1.Amount != "123456789012345678.123456789012345678" {
		t.Fatalf("NUMERIC(38,18) 精度丢失: %q", r1.Amount)
	}
	if r1.Day.UTC().Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("DATE 映射不符: %v", r1.Day)
	}
	wantAt1 := time.Date(2026, 12, 20, 20, 34, 56, 123456000, time.UTC)
	if !r1.At.UTC().Equal(wantAt1) {
		t.Fatalf("TIMESTAMPTZ 映射不符: got=%v want=%v", r1.At.UTC(), wantAt1)
	}
	if r1.NullText != nil || r1.NullInt != nil || r1.NullTime != nil {
		t.Fatalf("NULL 列应为 nil: text=%v int=%v time=%v", r1.NullText, r1.NullInt, r1.NullTime)
	}

	r2 := rows[1]
	if r2.UID != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || r2.Mood != "sad" {
		t.Fatalf("第二行 UUID/ENUM 不符: %+v", r2)
	}
	if r2.Meta != nil {
		t.Fatalf("JSONB NULL 应为 nil map: %#v", r2.Meta)
	}
	if r2.Tags == nil || len(r2.Tags) != 0 {
		t.Fatalf("空 TEXT[] 应为非 nil 空切片: %#v", r2.Tags)
	}
	if len(r2.Nums) != 1 || r2.Nums[0] != 0 {
		t.Fatalf("INTEGER[] {0} 不符: %#v", r2.Nums)
	}
	if r2.Amount != "-0.000000000000000001" {
		t.Fatalf("负 NUMERIC(38,18) 不符: %q", r2.Amount)
	}
	wantAt2 := time.Date(2026, 12, 20, 12, 34, 56, 654321000, time.UTC)
	if !r2.At.UTC().Equal(wantAt2) {
		t.Fatalf("带偏移 TIMESTAMPTZ 未归一化: got=%v want=%v", r2.At.UTC(), wantAt2)
	}
	if r2.NullText == nil || *r2.NullText != "hello" || r2.NullInt == nil || *r2.NullInt != 42 || r2.NullTime == nil || !r2.NullTime.UTC().Equal(time.Date(2026, 12, 20, 12, 34, 56, 123456000, time.UTC)) {
		t.Fatalf("可空列非空值映射不符: text=%v int=%v time=%v", r2.NullText, r2.NullInt, r2.NullTime)
	}

	// QueryBuilder 写入：数组/枚举/NUMERIC 字符串/UUID/时间参数编码 + InsertGetID 回填。
	at := time.Date(2026, 12, 22, 8, 0, 0, 987654000, time.UTC)
	newID, err := db.Table("pg18_types").InsertGetID(ctx, map[string]any{
		"uid":           "12121212-3434-5656-7878-909090909090",
		"meta":          map[string]any{"k": "insert", "ok": true},
		"tags":          []string{"x", "y,z"},
		"nums":          []int32{4, 5, -6},
		"mood":          "sad",
		"amount":        "0.000000000000000123",
		"day":           time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		"at":            at,
		"nullable_text": "nt",
		"nullable_int":  int64(7),
		"nullable_time": at.Add(time.Hour),
	})
	if err != nil || newID <= 100 {
		t.Fatalf("InsertGetID 类型写入失败: id=%d err=%v", newID, err)
	}
	inserted, err := database.QueryAs[pg18TypeRow](ctx, db, selectAll+` LIMIT 1 OFFSET 2`)
	if err != nil || len(inserted) != 1 {
		t.Fatalf("读取新插入行失败: %v len=%d", err, len(inserted))
	}
	ri := inserted[0]
	if ri.ID != newID || ri.UID != "12121212-3434-5656-7878-909090909090" || ri.Mood != "sad" || ri.Amount != "0.000000000000000123" {
		t.Fatalf("写入后 UUID/ENUM/NUMERIC 不符: %+v", ri)
	}
	if len(ri.Tags) != 2 || ri.Tags[0] != "x" || ri.Tags[1] != "y,z" || len(ri.Nums) != 3 || ri.Nums[2] != -6 {
		t.Fatalf("写入后数组不符: tags=%#v nums=%#v", ri.Tags, ri.Nums)
	}
	if !ri.At.UTC().Equal(at) || !ri.NullTime.Equal(at.Add(time.Hour)) || ri.NullText == nil || *ri.NullText != "nt" || ri.NullInt == nil || *ri.NullInt != 7 {
		t.Fatalf("写入后时间/NULL 值不符: %+v", ri)
	}

	// Update：数组改空、枚举切换、NUMERIC 更新、显式 NULL 覆盖。
	n, err := db.Table("pg18_types").Where("id", newID).Update(ctx, map[string]any{
		"meta":          map[string]any{"u": true},
		"tags":          []string{},
		"nums":          []int32{9},
		"mood":          "happy",
		"amount":        "-123456789012345678.000000000000000001",
		"nullable_text": nil,
	})
	if err != nil || n != 1 {
		t.Fatalf("Update 类型写入失败: n=%d err=%v", n, err)
	}
	updated, err := database.QueryAs[pg18TypeRow](ctx, db, selectAll+` LIMIT 1 OFFSET 2`)
	if err != nil || len(updated) != 1 {
		t.Fatalf("更新后读取失败: %v", err)
	}
	ru := updated[0]
	if ru.Meta["u"] != true || ru.Tags == nil || len(ru.Tags) != 0 || len(ru.Nums) != 1 || ru.Nums[0] != 9 ||
		ru.Mood != "happy" || ru.Amount != "-123456789012345678.000000000000000001" || ru.NullText != nil {
		t.Fatalf("Update 后类型值不符: %+v", ru)
	}

	// 枚举非法值被 PostgreSQL 拒绝，且不产生错误行为静默成功。
	_, err = db.Table("pg18_types").Insert(ctx, map[string]any{
		"uid": "12121212-3434-5656-7878-909090909091", "meta": nil, "tags": []string{}, "nums": []int32{},
		"mood": "unknown-mood", "amount": "1.000000000000000000", "day": time.Now().UTC(), "at": time.Now().UTC(),
	})
	if err == nil {
		t.Fatal("非法枚举值应被拒绝")
	}
	var ee *errs.Error
	if !errors.As(err, &ee) {
		t.Fatalf("非法枚举错误应统一为 *errs.Error: %v", err)
	}
}
