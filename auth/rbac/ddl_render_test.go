package rbac

import (
	"strings"
	"testing"
)

// rbacTablesDDL PostgreSQL 渲染断言（四表 DDL 经 schema.Builder）。
func TestRBACTablesDDL(t *testing.T) {
	stmts := rbacTablesDDL()
	found := map[string]string{}
	for _, stmt := range stmts {
		for _, name := range []string{"roles", "permissions", "role_permissions", "user_roles"} {
			if strings.Contains(stmt, `"`+name+`"`) {
				found[name] = stmt
			}
		}
	}
	if len(found) != 4 {
		t.Fatalf("应有四表 DDL: %v", found)
	}
	for _, sub := range []string{`"id" BIGSERIAL PRIMARY KEY`, `TIMESTAMPTZ NOT NULL DEFAULT now()`} {
		if !strings.Contains(found["roles"], sub) {
			t.Fatalf("roles DDL 缺失 %q: %s", sub, found["roles"])
		}
	}
	if !strings.Contains(found["role_permissions"], `PRIMARY KEY ("role_id", "permission_id")`) {
		t.Fatalf("复合主键 DDL 不符: %s", found["role_permissions"])
	}
	for _, name := range []string{"roles", "permissions"} {
		if !strings.Contains(found[name], "deleted_at") {
			t.Fatalf("%s 缺软删除列", name)
		}
	}
}
