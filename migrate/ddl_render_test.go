package migrate

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

// ---- v1.4.0 C1b：migrationsTableDDL 三方言渲染断言 ----
// （DDL 构造从硬编码副本迁移至 schema.Builder，离线断言防回归。）

func TestMigrationsTableDDLThreeDialects(t *testing.T) {
	// PG
	pg := migrationsTableDDL(database.DialectPostgres)
	if len(pg) != 1 {
		t.Fatalf("PG 应一条 DDL: %v", pg)
	}
	for _, sub := range []string{`"version" BIGSERIAL PRIMARY KEY`, `VARCHAR(255) NOT NULL UNIQUE`, `BIGINT NOT NULL`, `DEFAULT now()`, `"rise_migrations"`, `"checksum" VARCHAR(64)`} {
		if !strings.Contains(pg[0], sub) {
			t.Fatalf("PG DDL 缺失 %q: %s", sub, pg[0])
		}
	}
	// MySQL
	my := migrationsTableDDL(database.DialectMySQL)
	if len(my) != 1 {
		t.Fatalf("MySQL 应一条 DDL: %v", my)
	}
	for _, sub := range []string{"NOT NULL AUTO_INCREMENT PRIMARY KEY", "CURRENT_TIMESTAMP(6)", "`rise_migrations`", "BIGINT NOT NULL", "`checksum` VARCHAR(64)"} {
		if !strings.Contains(my[0], sub) {
			t.Fatalf("MySQL DDL 缺失 %q: %s", sub, my[0])
		}
	}
	// SQLite
	sq := migrationsTableDDL(database.DialectSQLite)
	if len(sq) != 1 {
		t.Fatalf("SQLite 应一条 DDL: %v", sq)
	}
	for _, sub := range []string{"INTEGER PRIMARY KEY AUTOINCREMENT", "TEXT NOT NULL DEFAULT (datetime('now'))", `"rise_migrations"`, "BIGINT NOT NULL", `"checksum" VARCHAR(64)`} {
		if !strings.Contains(sq[0], sub) {
			t.Fatalf("SQLite DDL 缺失 %q: %s", sub, sq[0])
		}
	}
}
