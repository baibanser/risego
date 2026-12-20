// Package rbac 提供 RBAC 表约定与 Policy 集成（ADR-013，v1.3.0）：
// 角色/权限四表（roles/permissions/role_permissions/user_roles）+ Store（授权操作）
// + Middleware（Token → 自动查表装配 Principal.Permissions）+ SeedDefaults（幂等种子）。
//
// 零配置打通：bootstrap 用 rbac.Middleware 替代 TokenAuth 后，
// RequirePermission 直接生效（权限实时查 DB，吊销即时生效）。
package rbac

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/schema"
)

// EnsureTables 幂等创建 RBAC 四表（ADR-013 表约定；DDL 经 schema.Builder 渲染）。
func EnsureTables(ctx context.Context, db *database.DB) error {
	for _, stmt := range rbacTablesDDL() {
		if _, err := db.Raw(ctx, stmt); err != nil {
			return errs.Wrap(err, "internal_error", "rbac: 建表失败")
		}
	}
	return nil
}

// rbacTablesDDL 四表 DDL（PostgreSQL；纯函数供离线断言）。
func rbacTablesDDL() []string {
	b := schema.NewBuilder()
	b.Create("roles", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 64).Unique()
		t.String("description", 255).Nullable()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	b.Create("permissions", func(t *schema.Table) {
		t.BigIncrements("id")
		t.String("name", 128).Unique()
		t.String("description", 255).Nullable()
		t.TimestampsTZ()
		t.SoftDeletesTZ()
	})
	b.Create("role_permissions", func(t *schema.Table) {
		t.BigInteger("role_id")
		t.BigInteger("permission_id")
		t.PrimaryKey("role_id", "permission_id")
	})
	b.Create("user_roles", func(t *schema.Table) {
		t.BigInteger("user_id")
		t.BigInteger("role_id")
		t.PrimaryKey("user_id", "role_id")
	})
	return b.Statements()
}
