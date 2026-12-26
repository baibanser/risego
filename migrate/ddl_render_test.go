package migrate

import (
	"strings"
	"testing"
)

// migrationsTableDDL PostgreSQL 渲染断言（DDL 构造经 schema.Builder，离线断言防回归）。
func TestMigrationsTableDDL(t *testing.T) {
	pg := migrationsTableDDL()
	if len(pg) != 1 {
		t.Fatalf("应一条 DDL: %v", pg)
	}
	for _, sub := range []string{`"version" BIGSERIAL PRIMARY KEY`, `VARCHAR(255) NOT NULL UNIQUE`, `BIGINT NOT NULL`, `DEFAULT now()`, `"rise_migrations"`, `"checksum" VARCHAR(128)`} {
		if !strings.Contains(pg[0], sub) {
			t.Fatalf("DDL 缺失 %q: %s", sub, pg[0])
		}
	}
}
