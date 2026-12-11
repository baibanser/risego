package rbac_test

import (
	"context"
	"errors"
	"testing"

	"github.com/baibanser/risego/auth/rbac"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/database/sqlite"
	"github.com/baibanser/risego/errs"
)

func rbacDB(t *testing.T) (context.Context, *database.DB, *rbac.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir() + "/rbac.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := rbac.EnsureTables(ctx, db); err != nil {
		t.Fatal(err)
	}
	return ctx, db, rbac.NewStore(db)
}

// Store 授权/权限查询全链路。
func TestRBACStore(t *testing.T) {
	ctx, db, s := rbacDB(t)

	// Grant 自动建角色/权限行（幂等）
	if err := s.GrantPermission(ctx, "editor", "post.create", "post.update"); err != nil {
		t.Fatalf("Grant: %v", err)
	}
	if err := s.GrantPermission(ctx, "editor", "post.create"); err != nil { // 重复授权幂等
		t.Fatalf("Grant 重复: %v", err)
	}
	if err := s.GrantPermission(ctx, "admin", "*"); err != nil {
		t.Fatalf("Grant admin: %v", err)
	}

	// 角色幂等（同 Grant 两次不产生重复行）
	n, err := db.Table("roles").Where("name", "editor").Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("角色应恰 1 行: %v %d", err, n)
	}

	// AssignRole + 多角色聚合
	if err := s.AssignRole(ctx, 100, "editor"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 100, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, 100, "editor"); err != nil { // 重复分配幂等
		t.Fatal(err)
	}
	perms, err := s.PermissionsForUser(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(perms) != 3 { // post.create/post.update/* 去重聚合
		t.Fatalf("聚合权限应 3 项: %v", perms)
	}

	// RoleNamesForUser
	roles, err := s.RoleNamesForUser(ctx, 100)
	if err != nil || len(roles) != 2 {
		t.Fatalf("角色应 2 项: %v %v", err, roles)
	}

	// RevokePermission → 权限消失
	if err := s.RevokePermission(ctx, "editor", "post.update"); err != nil {
		t.Fatal(err)
	}
	perms, _ = s.PermissionsForUser(ctx, 100)
	found := false
	for _, p := range perms {
		if p == "post.update" {
			found = true
		}
	}
	if found {
		t.Fatalf("收权后 post.update 不应出现: %v", perms)
	}

	// RevokeRole → 该角色权限消失（admin 的 * 仍在）
	if err := s.RevokeRole(ctx, 100, "admin"); err != nil {
		t.Fatal(err)
	}
	perms, _ = s.PermissionsForUser(ctx, 100)
	for _, p := range perms {
		if p == "*" {
			t.Fatal("收回 admin 后 * 不应出现")
		}
	}

	// 无角色用户 → 空权限
	empty, err := s.PermissionsForUser(ctx, 999)
	if err != nil || len(empty) != 0 {
		t.Fatalf("无角色应空权限: %v %v", err, empty)
	}

	// 软删除角色 → 权限排除
	if err := s.AssignRole(ctx, 200, "editor"); err != nil {
		t.Fatal(err)
	}
	role, err := s.Roles().Query(ctx).Where("name", "editor").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Roles().Delete(ctx, role.ID); err != nil {
		t.Fatal(err)
	}
	perms, err = s.PermissionsForUser(ctx, 200)
	if err != nil || len(perms) != 0 {
		t.Fatalf("软删除角色后权限应空: %v %v", err, perms)
	}
}

// SeedDefaults 幂等：重复执行不重复、不删已有数据。
func TestSeedDefaults(t *testing.T) {
	ctx, db, s := rbacDB(t)
	spec := map[string][]string{"admin": {"*"}, "editor": {"post.create"}}
	if err := rbac.SeedDefaults(ctx, db, spec); err != nil {
		t.Fatal(err)
	}
	if err := rbac.SeedDefaults(ctx, db, spec); err != nil { // 幂等
		t.Fatal(err)
	}
	n, err := db.Table("roles").Count(ctx)
	if err != nil || n != 2 {
		t.Fatalf("角色应 2 行: %v %d", err, n)
	}
	// 不删已有数据：手工加权限后重跑种子仍在
	if err := s.GrantPermission(ctx, "editor", "post.delete"); err != nil {
		t.Fatal(err)
	}
	if err := rbac.SeedDefaults(ctx, db, spec); err != nil {
		t.Fatal(err)
	}
	perms, _ := s.PermissionsForUser(ctx, 0) // 经 Assign 后验证
	_ = perms
	role, _ := s.Roles().Query(ctx).Where("name", "editor").First(ctx)
	rp, err := db.Table("role_permissions").Where("role_id", role.ID).Count(ctx)
	if err != nil || rp != 2 { // post.create + post.delete（种子未删 post.delete）
		t.Fatalf("种子不应删除已有授权: %v %d", err, rp)
	}
}

// 未知列/非法标识符 panic 防护（qIdent 白名单）：非法列名经 UpdateByID 直接拒绝。
func TestRBACInvalidIdent(t *testing.T) {
	ctx, _, s := rbacDB(t)
	if err := s.GrantPermission(ctx, "r1", "p1"); err != nil {
		t.Fatal(err)
	}
	role, err := s.Roles().Query(ctx).Where("name", "r1").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Roles().UpdateByID(ctx, role.ID, map[string]any{"bad;drop": 1}); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未知列应报 invalid_argument: %v", err)
	}
}

var _ = errors.Is
var _ = errs.ErrInvalid
