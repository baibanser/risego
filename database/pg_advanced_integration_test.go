//go:build integration

package database_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/database"
)

type pgAdvancedDoc struct {
	ID    int64  `db:"id"`
	Title string `db:"title"`
}

// ADR-051：验证 pg_notify 事务提交/回滚配方与显式 regconfig 全文检索配方（不新增核心 API）。
func TestPGAdvancedRecipes(t *testing.T) {
	ctx := context.Background()
	_, db := txDBWithOptions(t)

	// --- NOTIFY：LISTEN 专用连接（测试内直接使用 pgx 边界，不污染池） ---
	channel := fmt.Sprintf("rise_pg_adv_%d", time.Now().UnixNano())
	conn, err := db.Pool().Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listener conn: %v", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "UNLISTEN *")
		conn.Release()
	}()
	qch, err := database.QuoteIdent(channel)
	if err != nil {
		t.Fatalf("quote channel: %v", err)
	}
	if _, err := conn.Exec(ctx, "LISTEN "+qch); err != nil {
		t.Fatalf("LISTEN: %v", err)
	}
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, e := tx.Exec(ctx, "SELECT pg_notify($1, $2)", channel, "committed")
		return e
	}); err != nil {
		t.Fatalf("notify commit tx: %v", err)
	}
	nctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	n, err := conn.Conn().WaitForNotification(nctx)
	cancel()
	if err != nil {
		t.Fatalf("wait committed notification: %v", err)
	}
	if n.Payload != "committed" {
		t.Fatalf("payload 错误: %q", n.Payload)
	}
	// 回滚事务的通知不得送达；随后提交 sentinel 应成为下一条通知。
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		if _, e := tx.Exec(ctx, "SELECT pg_notify($1, $2)", channel, "rolled_back"); e != nil {
			return e
		}
		return errors.New("force rollback")
	}); err == nil {
		t.Fatal("事务应回滚")
	}
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		_, e := tx.Exec(ctx, "SELECT pg_notify($1, $2)", channel, "after")
		return e
	}); err != nil {
		t.Fatalf("notify after tx: %v", err)
	}
	nctx2, cancel2 := context.WithTimeout(ctx, 2*time.Second)
	n, err = conn.Conn().WaitForNotification(nctx2)
	cancel2()
	if err != nil {
		t.Fatalf("wait after notification: %v", err)
	}
	if n.Payload != "after" {
		t.Fatalf("回滚通知不应送达，实际收到: %q", n.Payload)
	}

	// --- 全文检索：显式 regconfig 生成列 + GIN + QueryAs 参数化查询 ---
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS "pg_adv_doc"`,
		`CREATE TABLE "pg_adv_doc" (
  id BIGSERIAL PRIMARY KEY,
  tenant_id TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  search_vector tsvector GENERATED ALWAYS AS (
    to_tsvector('simple'::regconfig, coalesce(title, '') || ' ' || coalesce(body, ''))
  ) STORED
)`,
		`CREATE INDEX "idx_pg_adv_doc_search" ON "pg_adv_doc" USING GIN (search_vector)`,
		`INSERT INTO "pg_adv_doc" (tenant_id, title, body) VALUES
  ('a', 'PostgreSQL full text', 'RiseGo recipe'),
  ('b', 'PostgreSQL full text', 'Other tenant'),
  ('a', 'Unrelated', 'nothing here')`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("fulltext ddl/data: %v", err)
		}
	}
	docs, err := database.QueryAs[pgAdvancedDoc](ctx, db,
		`SELECT id, title FROM "pg_adv_doc"
WHERE "search_vector" @@ websearch_to_tsquery('simple'::regconfig, $1) AND "tenant_id" = $2
ORDER BY id LIMIT 10`, "PostgreSQL recipe", "a")
	if err != nil {
		t.Fatalf("fulltext QueryAs: %v", err)
	}
	if len(docs) != 1 || docs[0].Title != "PostgreSQL full text" || docs[0].ID == 0 {
		t.Fatalf("全文检索/租户过滤结果错误: %+v", docs)
	}

	// --- pgvector：扩展存在时验证配方，未安装明确跳过（部署前预检） ---
	var hasVector bool
	rows, qerr := db.Query(ctx, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')")
	if qerr != nil {
		t.Fatalf("probe pgvector: %v", qerr)
	}
	if rows.Next() {
		vals, verr := rows.Values()
		if verr != nil || len(vals) == 0 {
			rows.Close()
			t.Fatalf("probe pgvector values: %v", verr)
		}
		hasVector, _ = vals[0].(bool)
	}
	rows.Close()
	if !hasVector {
		t.Log("pgvector 扩展未安装，跳过 pgvector 配方验证（需部署前预检/安装）")
		return
	}
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS "pg_adv_vec"`,
		`CREATE TABLE "pg_adv_vec" (id BIGSERIAL PRIMARY KEY, embedding vector(3))`,
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("pgvector ddl: %v", err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO "pg_adv_vec" (embedding) VALUES ($1::text::vector), ($2::text::vector)`,
		"[1,1,1]", "[0,0,1]"); err != nil {
		t.Fatalf("pgvector insert: %v", err)
	}
	rows, err = db.Query(ctx, `SELECT id FROM "pg_adv_vec" ORDER BY embedding <=> $1::text::vector LIMIT 1`, "[0,0,0.9]")
	if err != nil {
		t.Fatalf("pgvector query: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("pgvector 查询未返回行")
	}
	vals, err := rows.Values()
	if err != nil || len(vals) == 0 || fmt.Sprint(vals[0]) != "2" {
		t.Fatalf("pgvector 最近邻结果错误: %#v err=%v", vals, err)
	}
}
