package database_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

// F-04：真库执行 WhereRaw 字面量 ? 与占位符数量校验。
func TestPGWhereRawLiteralQuestionMark(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE "raw_item" (id INTEGER PRIMARY KEY, note TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("raw_item").InsertAll(ctx, []map[string]any{
		{"id": 1, "note": "? hello"},
		{"id": 2, "note": "plain"},
	}); err != nil {
		t.Fatal(err)
	}
	// 字面量 '?' 位于引号内不应被当作占位符
	rows, err := db.Table("raw_item").
		WhereRaw("note <> '?' AND id > ?", 0).NoLimit().Get(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("WhereRaw 字面量 ?: %v rows=%d", err, len(rows))
	}

	if _, err := db.Table("raw_item").WhereRaw("id > ? AND note = ?", 0).NoLimit().Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("占位符数量不匹配应报 invalid_argument: %v", err)
	}
}
