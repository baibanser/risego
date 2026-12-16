//go:build integration

// MySQL 方言集成测试（ADR-012；需设置 RISEGO_TEST_MYSQL_DSN，否则跳过）。
package mysql_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/mysql"
	"github.com/baibanser/risego/errs"
)

func mysqlDB(t *testing.T) (context.Context, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv("RISEGO_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("未设置 RISEGO_TEST_MYSQL_DSN")
	}
	db, err := mysql.Open(dsn)
	if err != nil {
		t.Skipf("MySQL 不可用: %v", err)
	}
	return ctx, db
}

// QueryBuilder CRUD 平价：Where/Limit/Insert/Upsert(ON DUPLICATE KEY)/First/Value。
func TestMySQLQueryCRUD(t *testing.T) {
	ctx, db := mysqlDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mq_user` (\n"+
		"  id BIGINT AUTO_INCREMENT PRIMARY KEY,\n"+
		"  username VARCHAR(32) NOT NULL UNIQUE,\n"+
		"  status INT NOT NULL DEFAULT 1,\n"+
		"  meta JSON NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mq_user`")
	})

	// InsertGetID（经 IDInsertExecer）
	id, err := db.Table("mq_user").InsertGetID(ctx, map[string]any{"username": "tom"})
	if err != nil {
		t.Fatalf("InsertGetID: %v", err)
	}
	if id == 0 {
		t.Fatal("自增 ID 应回填")
	}

	// Upsert（ON DUPLICATE KEY UPDATE）
	if _, err := db.Table("mq_user").Upsert(ctx,
		map[string]any{"username": "tom", "status": 2}, []string{"username"}, []string{"status"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// First
	row, err := db.Table("mq_user").Where("username", "tom").First(ctx)
	if err != nil {
		t.Fatalf("First: %v", err)
	}
	if v, _ := row["status"].(int64); v != 2 {
		t.Fatalf("Upsert 后 status 应为 2: %+v", row)
	}

	// First 未命中 → ErrNotFound
	if _, err := db.Table("mq_user").Where("username", "nope").First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未命中应 ErrNotFound: %v", err)
	}

	// Value
	name, err := db.Table("mq_user").Where("id", id).Value(ctx, "username")
	if err != nil || name != "tom" {
		t.Fatalf("Value: %v %v", err, name)
	}
}

// CORE-003：MySQL Value/Get 返回类型契约。
// go-sql-driver 文本协议对 VARCHAR/TEXT/JSON 返回 []byte，须按列类型归一为 string
// （与 pgx/PG 行为一致）；BLOB 保持 []byte；NULL 保持 nil；DATETIME 经 parseTime 为 time.Time。
func TestMySQLValueTypeContract(t *testing.T) {
	ctx, db := mysqlDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mq_type_doc` (\n"+
		"  id BIGINT AUTO_INCREMENT PRIMARY KEY,\n"+
		"  name VARCHAR(64) NOT NULL,\n"+
		"  note TEXT NULL,\n"+
		"  payload BLOB NULL,\n"+
		"  applied_at DATETIME NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mq_type_doc`")
	})
	if _, err := db.Table("mq_type_doc").Insert(ctx, map[string]any{
		"name": "a", "note": "hello", "payload": []byte{0x01, 0x02},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Table("mq_type_doc").Field("name", "note", "payload", "applied_at").NoLimit().Get(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("Get: %v rows=%d", err, len(rows))
	}
	r := rows[0]
	if s, ok := r["name"].(string); !ok || s != "a" {
		t.Fatalf("VARCHAR 应返回 string, got %T: %v", r["name"], r["name"])
	}
	if s, ok := r["note"].(string); !ok || s != "hello" {
		t.Fatalf("TEXT 应返回 string, got %T: %v", r["note"], r["note"])
	}
	if b, ok := r["payload"].([]byte); !ok || len(b) != 2 || b[0] != 0x01 {
		t.Fatalf("BLOB 应保持 []byte, got %T: %v", r["payload"], r["payload"])
	}
	if r["applied_at"] != nil {
		t.Fatalf("NULL 应保持 nil, got %T: %v", r["applied_at"], r["applied_at"])
	}
	v, err := db.Table("mq_type_doc").Where("name", "a").Value(ctx, "note")
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.(string); !ok || s != "hello" {
		t.Fatalf("Value TEXT 应返回 string, got %T: %v", v, v)
	}
}

// v1.7.7 P1-03：MySQL 事务内唯一冲突同样映射为 db.unique_violation。
func TestMySQLTxErrorClassification(t *testing.T) {
	ctx, db := mysqlDB(t)
	if _, err := db.Raw(ctx, "CREATE TABLE IF NOT EXISTS `mq_tx_u` (id BIGINT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(32) NOT NULL UNIQUE)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Raw(context.Background(), "DROP TABLE IF EXISTS `mq_tx_u`")
	})
	err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("mq_tx_u").Insert(ctx, map[string]any{"name": "a"}); err != nil {
			return err
		}
		_, err := tx.Table("mq_tx_u").Insert(ctx, map[string]any{"name": "a"})
		return err
	})
	if !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("MySQL 事务内唯一冲突应映射 db.unique_violation: %v", err)
	}
}
