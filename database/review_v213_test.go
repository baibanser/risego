package database_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/internal/testpg"
)

// S-01：WithDebugTxGuard 必须拦截 Raw/QueryRaw，且绕过后的写入不得泄漏出事务。
func TestReviewV213TxGuardCoversRawAndQueryRaw(t *testing.T) {
	ctx, db := openTestDB(t, database.WithDebugTxGuard())
	if _, err := db.Raw(ctx, `CREATE TABLE v213_guard (id INT PRIMARY KEY, v TEXT)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	panicked := func(fn func()) (got bool) {
		defer func() {
			if recover() != nil {
				got = true
			}
		}()
		fn()
		return false
	}
	if !panicked(func() {
		_ = db.Transaction(ctx, func(tctx context.Context, tx *database.Tx) error {
			_, _ = db.Raw(tctx, `INSERT INTO v213_guard (id, v) VALUES (1, 'x')`)
			return errors.New("rollback")
		})
	}) {
		t.Fatal("事务内 db.Raw 应触发 TxGuard panic")
	}
	if !panicked(func() {
		_ = db.Transaction(ctx, func(tctx context.Context, tx *database.Tx) error {
			_, _ = db.QueryRaw(tctx, `SELECT 1`)
			return errors.New("rollback")
		})
	}) {
		t.Fatal("事务内 db.QueryRaw 应触发 TxGuard panic")
	}
	rows, err := db.QueryRaw(ctx, `SELECT COUNT(*) AS n FROM v213_guard`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := rows[0]["n"].(int64); n != 0 {
		t.Fatalf("回滚后不应有写入行，实际 %d", n)
	}
}

// U-01/S-03：statement_timeout(57014) 映射 timeout/504；Ping/WithRetry 返回标准 *errs.Error。
func TestReviewV213TimeoutMappingAndStdErrors(t *testing.T) {
	ctx, db := openTestDB(t)
	err := db.Transaction(ctx, func(tctx context.Context, tx *database.Tx) error {
		if _, err := tx.Exec(tctx, `SET LOCAL statement_timeout = 50`); err != nil {
			return err
		}
		_, err := tx.Exec(tctx, `SELECT pg_sleep(2)`)
		return err
	})
	var ee *errs.Error
	if !errors.As(err, &ee) || !errors.Is(err, errs.ErrTimeout) || ee.Status != 504 {
		t.Fatalf("57014 应映射 timeout/504，实际 %v", err)
	}

	pool, err := database.Open(ctx, database.Options{DSN: testpg.DSN(t)})
	if err != nil {
		t.Fatal(err)
	}
	closed := database.New(pool)
	closed.Close()
	if perr := closed.Ping(ctx); perr == nil || !errors.As(perr, &ee) {
		t.Fatalf("Ping(关闭池) 应返回 *errs.Error，实际 %T %v", perr, perr)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	werr := db.WithRetry(cctx, 2, func(context.Context) error { return nil })
	if !errors.As(werr, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("WithRetry(ctx 取消) 应返回 client_closed/499，实际 %v", werr)
	}
}

// U-02：UpsertWithOptions 支持部分唯一索引谓词；普通 Upsert 在唯一匹配时自动推断一次。
func TestReviewV213UpsertPartialUniqueIndex(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_upsert_partial (
  id BIGSERIAL PRIMARY KEY,
  email TEXT NOT NULL,
  name TEXT NOT NULL,
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `CREATE UNIQUE INDEX v213_upsert_partial_email_uniq ON v213_upsert_partial (email) WHERE deleted_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("v213_upsert_partial").UpsertWithOptions(ctx,
		map[string]any{"email": "a@x", "name": "n1"}, []string{"email"}, []string{"name"},
		database.WithConflictWhere("deleted_at IS NULL")); err != nil {
		t.Fatalf("UpsertWithOptions: %v", err)
	}
	if _, err := db.Table("v213_upsert_partial").UpsertWithOptions(ctx,
		map[string]any{"email": "a@x", "name": "n2"}, []string{"email"}, []string{"name"},
		database.WithConflictWhere("deleted_at IS NULL")); err != nil {
		t.Fatalf("UpsertWithOptions 更新: %v", err)
	}
	rows, err := db.QueryRaw(ctx, `SELECT name FROM v213_upsert_partial WHERE email = 'a@x'`)
	if err != nil || len(rows) != 1 || rows[0]["name"] != "n2" {
		t.Fatalf("UpsertWithOptions 结果不符: %v %v", rows, err)
	}
	// 未显式提供谓词：唯一匹配的部分唯一索引自动推断后重试成功。
	if _, err := db.Table("v213_upsert_partial").Upsert(ctx,
		map[string]any{"email": "b@x", "name": "n3"}, []string{"email"}, []string{"name"}); err != nil {
		t.Fatalf("部分唯一索引自动推断 Upsert: %v", err)
	}
	// 空谓词显式拒绝。
	if _, err := db.Table("v213_upsert_partial").UpsertWithOptions(ctx,
		map[string]any{"email": "c@x", "name": "n4"}, []string{"email"}, []string{"name"},
		database.WithConflictWhere("  ")); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空 WithConflictWhere 应 invalid_argument: %v", err)
	}
	// 42P10 映射为可诊断冲突错误（含 sqlstate meta）。
	err = nil
	if _, e := db.Table("v213_upsert_partial").Upsert(ctx,
		map[string]any{"email": "d@x", "name": "n5"}, []string{"name"}, []string{"name"}); e != nil {
		err = e
	}
	var ee *errs.Error
	if err == nil || !errors.As(err, &ee) || ee.Code != "conflict" || ee.Meta["sqlstate"] != "42P10" {
		t.Fatalf("42P10 应映射 conflict+meta sqlstate，实际 %v", err)
	}
}

// RR-01（ADR-101）：事务内普通 Upsert 遇 42P10 不做注定 25P02 的目录推断，快速返回带提示的冲突错误；
// 事务内显式 WithConflictWhere 正常。
func TestReviewV213UpsertAutoInferRejectedInsideTransaction(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_upsert_tx (
  id BIGSERIAL PRIMARY KEY,
  email TEXT NOT NULL,
  name TEXT NOT NULL,
  deleted_at TIMESTAMPTZ
)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw(ctx, `CREATE UNIQUE INDEX v213_upsert_tx_email_uniq ON v213_upsert_tx (email) WHERE deleted_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	err := db.Transaction(ctx, func(tctx context.Context, tx *database.Tx) error {
		_, e := tx.Table("v213_upsert_tx").Upsert(tctx,
			map[string]any{"email": "tx@x", "name": "n1"}, []string{"email"}, []string{"name"})
		return e
	})
	var ee *errs.Error
	if err == nil || !errors.As(err, &ee) || ee.Code != "conflict" || ee.Status != 409 || ee.Meta["sqlstate"] != "42P10" {
		t.Fatalf("事务内 42P10 应返回 conflict(409)+Meta.sqlstate=42P10，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "WithConflictWhere") || !strings.Contains(err.Error(), "事务内") {
		t.Fatalf("事务内 42P10 错误应明确提示显式 WithConflictWhere，实际 %v", err)
	}
	if err := db.Transaction(ctx, func(tctx context.Context, tx *database.Tx) error {
		_, e := tx.Table("v213_upsert_tx").UpsertWithOptions(tctx,
			map[string]any{"email": "tx@x", "name": "n1"}, []string{"email"}, []string{"name"},
			database.WithConflictWhere("deleted_at IS NULL"))
		return e
	}); err != nil {
		t.Fatalf("事务内显式 WithConflictWhere 应成功: %v", err)
	}
}

// P3-A：写路径列名单段、表名最多两段；构建期 invalid_argument（不执行 SQL）。
func TestReviewV213IdentifierRules(t *testing.T) {
	ctx, db := openTestDB(t)
	if _, err := db.Raw(ctx, `CREATE TABLE v213_ident (id INT, a TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table("v213_ident").Insert(ctx, map[string]any{"a.b": "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Insert 点号列键应 invalid_argument: %v", err)
	}
	if _, err := db.Table("v213_ident").Where("id", 1).Update(ctx, map[string]any{"a.b": "x"}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("Update 点号列键应 invalid_argument: %v", err)
	}
	if _, err := db.Table("a.b.c").Where("id", 1).Limit(1).Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("三段表名应 invalid_argument: %v", err)
	}
	if _, _, err := database.NewQueryBuilder("t").Join("a.b.c", database.On("t.id", "=", "a.b.c.id")).Where("t.id", 1).Limit(1).SQL(); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("三段 Join 表名应 invalid_argument: %v", err)
	}
}

// E-01：observedRows.Err 在 Scan 失败后立即返回非 nil 标准错误。
func TestReviewV213ObservedRowsErrAfterScanFailure(t *testing.T) {
	ctx, db := openTestDB(t)
	rows, err := db.Query(ctx, `SELECT 'abc'::text AS v`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("应有一行")
	}
	if err := rows.Scan(new(int64)); err == nil {
		t.Fatal("类型不匹配 Scan 应失败")
	}
	var ee *errs.Error
	if err := rows.Err(); err == nil || !errors.As(err, &ee) || !errors.Is(err, errs.ErrInternal) {
		t.Fatalf("Scan 失败后 Err 应返回标准化错误，实际 %v", err)
	}
	_ = time.Second
}
