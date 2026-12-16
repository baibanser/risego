package sqlite_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
)

// v1.7.5：SQLite 默认启用 busy_timeout/foreign_keys，单连接并 Ping；唯一冲突映射规范错误。
func TestSQLiteDefaultPragmasAndErrorMapping(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/cfg.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	rows, err := db.QueryRaw(ctx, "PRAGMA busy_timeout")
	if err != nil || len(rows) == 0 {
		t.Fatalf("PRAGMA busy_timeout: %v %v", rows, err)
	}
	if got := rows[0]["timeout"]; got != int64(5000) {
		// 不同驱动列名可能不同，兜底检查唯一值
		ok := false
		for _, v := range rows[0] {
			if v == int64(5000) {
				ok = true
			}
		}
		if !ok {
			t.Fatalf("busy_timeout 应为 5000: %v", rows)
		}
	}
	fkRows, err := db.QueryRaw(ctx, "PRAGMA foreign_keys")
	if err != nil || len(fkRows) == 0 {
		t.Fatalf("PRAGMA foreign_keys: %v %v", fkRows, err)
	}
	fk := false
	for _, v := range fkRows[0] {
		if v == int64(1) {
			fk = true
		}
	}
	if !fk {
		t.Fatalf("foreign_keys 应启用: %v", fkRows)
	}
	used, idle, max := db.PoolStats()
	if max != 1 || used < 0 || idle < 0 {
		t.Fatalf("默认单连接池统计不符: used=%d idle=%d max=%d", used, idle, max)
	}

	// 唯一冲突 → db.unique_violation
	if _, err := db.Raw(ctx, `CREATE TABLE "u" (id INTEGER PRIMARY KEY, name TEXT UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("u").Insert(ctx, map[string]any{"name": "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("u").Insert(ctx, map[string]any{"name": "a"}); !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("SQLite 唯一冲突应映射 db.unique_violation: %v", err)
	}
}

func TestSQLiteOpenWithConfig(t *testing.T) {
	db, err := sqlite.OpenWithConfig(t.TempDir()+"/c.db", sqlite.Config{
		MaxOpenConns: 2, BusyTimeout: 2_000_000_000, DisableForeignKeys: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, _, max := db.PoolStats()
	if max != 2 {
		t.Fatalf("自定义 MaxOpenConns 未生效: max=%d", max)
	}
	rows, err := db.QueryRaw(context.Background(), "PRAGMA foreign_keys")
	if err != nil || len(rows) == 0 {
		t.Fatalf("PRAGMA foreign_keys: %v %v", rows, err)
	}
	for _, v := range rows[0] {
		if v == int64(1) {
			t.Fatalf("DisableForeignKeys 应关闭外键: %v", rows)
		}
	}
	_ = database.Options{}
}

// v1.7.7 P1-03：SQLite 事务内唯一冲突/锁冲突同样经 classifyErr 映射（不再退化为 internal_error）。
func TestSQLiteTxErrorClassification(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/txerr.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := db.Raw(ctx, `CREATE TABLE "tx_u" (id INTEGER PRIMARY KEY, name TEXT UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, err := tx.Table("tx_u").Insert(ctx, map[string]any{"name": "a"}); err != nil {
			return err
		}
		_, err := tx.Table("tx_u").Insert(ctx, map[string]any{"name": "a"})
		return err
	})
	if !errors.Is(err, errs.ErrUniqueViolation) {
		t.Fatalf("事务内唯一冲突应映射 db.unique_violation: %v", err)
	}
}

// v1.7.7 P1-04：SQLite 适配器支持 DB.Ping 与 DB.Close 透传；关闭后就绪检查失败。
func TestSQLitePingAndClose(t *testing.T) {
	db, err := sqlite.Open(t.TempDir() + "/ping.db")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("打开后 Ping 应成功: %v", err)
	}
	db.Close()
	if err := db.Ping(ctx); err == nil {
		t.Fatal("关闭后 Ping 应返回错误")
	}
}
