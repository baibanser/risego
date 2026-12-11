package sqlite_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/baibanser/risego/database/sqlite"
)

// CORE-003：Value/Get 返回类型契约（SQLite 真实驱动验证）。
// TEXT 类列统一返回 string（与 pgx/PG 一致）；BLOB 保持 []byte；NULL 保持 nil。
func TestValueTextTypeContract(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/value.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if _, err := db.Raw(ctx, `CREATE TABLE "val_doc" (
  id INTEGER PRIMARY KEY,
  name TEXT,
  payload BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("val_doc").Insert(ctx, map[string]any{
		"id": 1, "name": "hello", "payload": []byte{0x01, 0x02, 0x00},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("val_doc").Insert(ctx, map[string]any{
		"id": 2, "name": "world",
	}); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Table("val_doc").Field("id", "name", "payload").NoLimit().Get(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatalf("Get: %v rows=%d", err, len(rows))
	}
	if s, ok := rows[0]["name"].(string); !ok || s != "hello" {
		t.Fatalf("TEXT 列应返回 string, got %T: %v", rows[0]["name"], rows[0]["name"])
	}
	if b, ok := rows[0]["payload"].([]byte); !ok || !bytes.Equal(b, []byte{0x01, 0x02, 0x00}) {
		t.Fatalf("BLOB 列应保持 []byte, got %T: %v", rows[0]["payload"], rows[0]["payload"])
	}
	if rows[1]["payload"] != nil {
		t.Fatalf("NULL 应保持 nil, got %T: %v", rows[1]["payload"], rows[1]["payload"])
	}

	v, err := db.Table("val_doc").Where("id", 2).Value(ctx, "name")
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.(string); !ok || s != "world" {
		t.Fatalf("Value TEXT 列应返回 string, got %T: %v", v, v)
	}
	if _, err := db.Table("val_doc").Where("id", 999).Value(ctx, "name"); err == nil {
		t.Fatal("未命中记录应返回错误")
	}
}
