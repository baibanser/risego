package rbac_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/auth/rbac"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
)

// TTL 缓存三段断言（ADR-013 预留优化，v1.3.1）：
// 命中 → 写失效清空 → TTL 过期重查。
func TestPermissionCache(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteForCache(t.TempDir() + "/cache.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := rbac.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := rbac.NewStoreWithCache(db, 2*time.Second)

	// 种子：editor 有 post.create
	if err := s.GrantPermission(ctx, "editor", "post.create"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 500, "editor"); err != nil {
		t.Fatal(err)
	}

	// 1. 首读查 DB → 1 项
	perms, err := s.PermissionsForUser(ctx, 500)
	if err != nil || len(perms) != 1 {
		t.Fatalf("首读: %v %v", err, perms)
	}

	// 2. 绕过 Store 直删数据行 → TTL 内二读仍返回旧值（证明命中缓存）
	if _, err := db.Raw(ctx, `DELETE FROM "role_permissions" WHERE permission_id = (SELECT id FROM "permissions" WHERE name = 'post.create')`); err != nil {
		t.Fatal(err)
	}
	perms, err = s.PermissionsForUser(ctx, 500)
	if err != nil || len(perms) != 1 {
		t.Fatalf("TTL 内二读应命中缓存（返回旧值）: %v %v", err, perms)
	}

	// 3. 写操作清空缓存 → 三读返回新值（空）
	if err := s.RevokeRole(ctx, 500, "editor"); err != nil {
		t.Fatal(err)
	}
	perms, err = s.PermissionsForUser(ctx, 500)
	if err != nil || len(perms) != 0 {
		t.Fatalf("写失效后应重查（空）: %v %v", err, perms)
	}

	// 4. TTL 过期 → 重新查 DB
	if err := s.AssignRole(ctx, 500, "editor"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PermissionsForUser(ctx, 500); err != nil { // 回填缓存
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond) // 超过 TTL(2s)
	if _, err := db.Raw(ctx, `DELETE FROM "role_permissions"`); err != nil {
		t.Fatal(err)
	}
	perms, err = s.PermissionsForUser(ctx, 500)
	if err != nil || len(perms) != 0 {
		t.Fatalf("TTL 过期后应重查（空）: %v %v", err, perms)
	}
}

// 默认 NewStore 无缓存：读两次，中间直删数据，第二次必须反映新值。
func TestNoCacheByDefault(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteForCache(t.TempDir() + "/nc.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := rbac.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := rbac.NewStore(db)
	if err := s.GrantPermission(ctx, "r1", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 600, "r1"); err != nil {
		t.Fatal(err)
	}
	if perms, _ := s.PermissionsForUser(ctx, 600); len(perms) != 1 {
		t.Fatalf("首读应 1 项")
	}
	if _, err := db.Raw(ctx, `DELETE FROM "role_permissions"`); err != nil {
		t.Fatal(err)
	}
	perms, err := s.PermissionsForUser(ctx, 600)
	if err != nil || len(perms) != 0 {
		t.Fatalf("默认无缓存应实时反映: %v %v", err, perms)
	}
}

// sqliteForCache 缓存测试用 DB。
func sqliteForCache(path string) (*database.DB, error) {
	return sqlite.Open(path)
}
