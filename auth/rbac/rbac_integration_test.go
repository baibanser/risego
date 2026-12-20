//go:build integration

// RBAC PG 集成（ADR-013；本地 RISEGO_TEST_PG_DSN 或 CI 容器）。
package rbac_test

import (
	"context"
	"os"
	"testing"

	"github.com/baibanser/risego/v2/auth/rbac"
	"github.com/baibanser/risego/v2/database"
)

func pgRBAC(t *testing.T) (context.Context, *rbac.Store) {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv("RISEGO_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("本地无 RISEGO_TEST_PG_DSN")
	}
	pool, err := database.Open(ctx, database.Options{DSN: dsn})
	if err != nil {
		t.Skipf("PG 不可用: %v", err)
	}
	db := database.New(pool)
	t.Cleanup(func() { db.Close() })
	if err := rbac.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	// 清理测试数据
	cctx := context.Background()
	for _, stmt := range []string{
		`DELETE FROM "user_roles" WHERE user_id IN (9001, 9002)`,
		`DELETE FROM "role_permissions" WHERE role_id IN (SELECT id FROM "roles" WHERE name LIKE 'itest-%')`,
		`DELETE FROM "roles" WHERE name LIKE 'itest-%'`,
		`DELETE FROM "permissions" WHERE name LIKE 'itest.%'`,
	} {
		if _, err := db.Raw(cctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, rbac.NewStore(db)
}

func TestPGRBAC(t *testing.T) {
	ctx, s := pgRBAC(t)

	if err := s.GrantPermission(ctx, "itest-admin", "itest.*"); err != nil {
		t.Fatal(err)
	}
	if err := s.GrantPermission(ctx, "itest-editor", "itest.post.create"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 9001, "itest-admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 9001, "itest-editor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 9002, "itest-editor"); err != nil {
		t.Fatal(err)
	}

	perms, err := s.PermissionsForUser(ctx, 9001)
	if err != nil || len(perms) != 2 {
		t.Fatalf("聚合权限应 2 项: %v %v", err, perms)
	}
	perms2, err := s.PermissionsForUser(ctx, 9002)
	if err != nil || len(perms2) != 1 {
		t.Fatalf("单角色应 1 项: %v %v", err, perms2)
	}

	// 收权即时生效
	if err := s.RevokeRole(ctx, 9001, "itest-admin"); err != nil {
		t.Fatal(err)
	}
	perms, _ = s.PermissionsForUser(ctx, 9001)
	if len(perms) != 1 {
		t.Fatalf("收回 admin 后应 1 项: %v", perms)
	}
}
