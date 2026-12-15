package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
)

// F-04：SQLite 真执行 WhereRaw 字面量 ? 与占位符数量校验。
func TestSQLiteWhereRawLiteralQuestionMark(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/raw.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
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
