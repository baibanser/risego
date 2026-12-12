// Package rbac 提供 RBAC 表约定与 Policy 集成（ADR-013，v1.3.0）：
// 角色/权限四表（roles/permissions/role_permissions/user_roles）+ Store（授权操作）
// + Middleware（Token → 自动查表装配 Principal.Permissions）+ SeedDefaults（幂等种子）。
//
// 零配置打通：bootstrap 用 rbac.Middleware 替代 TokenAuth 后，
// RequirePermission 直接生效（权限实时查 DB，吊销即时生效）。
package rbac

import (
	"context"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/schema"
)

// EnsureTables 幂等创建 RBAC 四表（ADR-013 表约定）。
// v1.4.0 C1c：DDL 经 schema.Builder 渲染（消除第四份方言类型映射副本——
// MySQL 分支此前无任何测试覆盖）；SQLite 下 BIGINT 列由原先的 INTEGER
// 改为 BIGINT（类型亲和等价，功能不变）。
func EnsureTables(ctx context.Context, db *database.DB) error {
	for _, stmt := range rbacTablesDDL(db.Dialect()) {
		if _, err := db.Raw(ctx, stmt); err != nil {
			return errs.Wrap(err, "internal_error", "rbac: 建表失败")
		}
	}
	return nil
}

// rbacTablesDDL 四表 DDL（按方言渲染；纯函数供离线断言）。
func rbacTablesDDL(d database.Dialect) []string {
	b := schema.NewBuilder().WithDialect(d)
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
