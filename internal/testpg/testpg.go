// Package testpg 为需要真实 PostgreSQL 的测试提供隔离 schema 的 DSN。
// 默认使用本地 postgres://root:root@localhost:5432/postgres（可用 RISEGO_TEST_PG_DSN 覆盖）；
// testing.Short() 模式下自动跳过。
package testpg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// DefaultDSN 本地开发默认 PostgreSQL DSN（root/root）。
const DefaultDSN = "postgres://root:root@localhost:5432/postgres?sslmode=disable" //nolint:gosec // 本地测试默认 DSN，CI/生产由 RISEGO_TEST_PG_DSN 注入

// DSN 创建一个独立 schema 并返回 search_path 指向该 schema 的 DSN；
// 测试结束后自动 DROP SCHEMA CASCADE。
func DSN(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short 模式跳过需要 PostgreSQL 的测试")
	}
	base := os.Getenv("RISEGO_TEST_PG_DSN")
	if base == "" {
		base = DefaultDSN
	}
	schema := "rise_test_" + randomHex(8)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("连接 PostgreSQL 失败（设置 RISEGO_TEST_PG_DSN 或启动本地 PG root/root）: %v", err)
	}
	if _, err := conn.Exec(ctx, `CREATE SCHEMA "`+schema+`"`); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("创建测试 schema 失败: %v", err)
	}
	_ = conn.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		_, _ = c.Exec(context.Background(), `DROP SCHEMA "`+schema+`" CASCADE`)
	})
	return withSearchPath(t, base, schema)
}

func withSearchPath(t testing.TB, base, schema string) string {
	t.Helper()
	if strings.Contains(base, "://") {
		u, err := url.Parse(base)
		if err != nil {
			t.Fatalf("解析 RISEGO_TEST_PG_DSN 失败: %v", err)
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		return u.String()
	}
	// keyword/value 形式：追加 options=-c search_path=...
	return base + " options='-c search_path=" + schema + "'"
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
