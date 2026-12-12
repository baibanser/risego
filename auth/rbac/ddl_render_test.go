package rbac

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/database"
)

// ---- v1.4.0 C1c：rbacTablesDDL 三方言渲染断言 ----
// （四表 DDL 从硬编码类型切换副本迁移至 schema.Builder——修复 MySQL
// 分支零测试盲区。）

func TestRBACTablesDDLThreeDialects(t *testing.T) {
	tables := func(d database.Dialect) map[string]string {
		// needle 按方言：MySQL backtick，其余双引号
		needle := func(name string) string {
			if d == database.DialectMySQL {
				return "`" + name + "`"
			}
			return `"` + name + `"`
		}
		out := map[string]string{}
		for _, stmt := range rbacTablesDDL(d) {
			for _, name := range []string{"roles", "permissions", "role_permissions", "user_roles"} {
				if strings.Contains(stmt, needle(name)) {
					out[name] = stmt
				}
			}
		}
		if len(out) != 4 {
			t.Fatalf("应有四表 DDL: %v", out)
		}
		return out
	}

	// PG
	pg := tables(database.DialectPostgres)
	for _, sub := range []string{`"id" BIGSERIAL PRIMARY KEY`, `TIMESTAMPTZ NOT NULL DEFAULT now()`, `PRIMARY KEY ("role_id", "permission_id")`} {
		if !strings.Contains(pg["roles"], sub) && !strings.Contains(pg["role_permissions"], sub) {
			t.Fatalf("PG DDL 缺失 %q", sub)
		}
	}
	// MySQL
	my := tables(database.DialectMySQL)
	for _, sub := range []string{"NOT NULL AUTO_INCREMENT PRIMARY KEY", "CURRENT_TIMESTAMP(6)", "PRIMARY KEY (`role_id`, `permission_id`)"} {
		if !strings.Contains(my["roles"], sub) && !strings.Contains(my["role_permissions"], sub) {
			t.Fatalf("MySQL DDL 缺失 %q", sub)
		}
	}
	// SQLite
	sq := tables(database.DialectSQLite)
	for _, sub := range []string{"INTEGER PRIMARY KEY AUTOINCREMENT", "TEXT NOT NULL DEFAULT (datetime('now'))", `PRIMARY KEY ("role_id", "permission_id")`} {
		if !strings.Contains(sq["roles"], sub) && !strings.Contains(sq["role_permissions"], sub) {
			t.Fatalf("SQLite DDL 缺失 %q", sub)
		}
	}
	// 软删除列三库存在（直接按语句检查，不经带引号 needle 的 tables 助手）
	for _, d := range []database.Dialect{database.DialectPostgres, database.DialectMySQL, database.DialectSQLite} {
		found := false
		for _, stmt := range rbacTablesDDL(d) {
			if strings.Contains(stmt, "deleted_at") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("roles 缺软删除列（方言 %v）", d)
		}
	}
}
