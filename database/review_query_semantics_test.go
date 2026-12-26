package database_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestReviewJSONPathTypedComparison(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE review_json (id SERIAL PRIMARY KEY, data JSONB NOT NULL)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO review_json (data) VALUES
  ('{"n": 5, "b": true, "tag": "5"}'),
  ('{"n": 150, "b": false, "tag": "100"}'),
  ('{"n": "100", "b": "true", "tag": "5"}')`); err != nil {
		t.Fatalf("插入: %v", err)
	}
	count := func(b *database.QueryBuilder) (int, error) {
		rows, err := b.NoLimit().Get(ctx)
		return len(rows), err
	}
	for _, val := range []any{100, "100"} {
		n, err := count(db.Table("review_json").WhereJSONPath("data", "$.n", ">", val))
		if err != nil || n != 1 {
			t.Fatalf("WhereJSONPath(n > %#v) = %d, %v; want 1 (只有 JSON number 150)", val, n, err)
		}
	}
	n, err := count(db.Table("review_json").WhereJSONPath("data", "$.b", "=", true))
	if err != nil || n != 1 {
		t.Fatalf("bool 比较 = %d, %v; want 1", n, err)
	}
	// 文本语义：数字形态字符串按字典序，'5' > '100' 为真；带引号/数字类型不匹配的行不参与。
	n, err = count(db.Table("review_json").WhereJSONTextPath("data", "$.tag", ">", "100"))
	if err != nil || n != 2 {
		t.Fatalf("WhereJSONTextPath tag > '100' = %d, %v; want 2", n, err)
	}
	// 文本形态的 JSON string 不应被数值比较命中，也不应因 ::numeric 转换报错。
	n, err = count(db.Table("review_json").WhereJSONPath("data", "$.n", ">", 1000))
	if err != nil || n != 0 {
		t.Fatalf("数值比较混合类型 = %d, %v; want 0 且无报错", n, err)
	}
	if _, _, err := database.NewQueryBuilder("review_json").
		WhereJSONPath("data", "$.n", ">", nil).Build(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("nil 值应 invalid_argument: %v", err)
	}
}

func TestReviewGroupedCountAndAggregateRejection(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE review_grp (g TEXT NOT NULL, v INTEGER NOT NULL)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO review_grp (g, v) VALUES ('a', 1), ('a', 2), ('b', 10)`); err != nil {
		t.Fatalf("插入: %v", err)
	}
	n, err := db.Table("review_grp").GroupBy("g").Count(ctx)
	if err != nil || n != 2 {
		t.Fatalf("GroupBy().Count() = %d, %v; want 2", n, err)
	}
	n, err = db.Table("review_grp").GroupBy("g").HavingRaw("SUM(v) > ?", 5).Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("GroupBy+Having Count = %d, %v; want 1", n, err)
	}
	for name, b := range map[string]*database.QueryBuilder{
		"group":    db.Table("review_grp").GroupBy("g"),
		"limit":    db.Table("review_grp").Limit(1),
		"page":     db.Table("review_grp").Page(1, 1),
		"distinct": db.Table("review_grp").Distinct("g"),
		"order":    db.Table("review_grp").OrderBy("v", database.Desc),
	} {
		if _, err := database.Sum[int64](ctx, b, "v"); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("aggregate(%s) 应 invalid_argument: %v", name, err)
		}
	}
}
