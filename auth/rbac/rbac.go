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
)

// EnsureTables 幂等创建 RBAC 四表（ADR-013 表约定；方言感知）。
func EnsureTables(ctx context.Context, db *database.DB) error {
	d := db.Dialect()
	rolePK := "BIGSERIAL PRIMARY KEY"
	roleTS := "TIMESTAMPTZ NOT NULL DEFAULT now()"
	soft := "TIMESTAMPTZ"
	bigint := "BIGINT"
	if d == database.DialectMySQL {
		rolePK = "BIGINT AUTO_INCREMENT PRIMARY KEY"
		roleTS = "DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)"
		soft = "DATETIME(6)"
		bigint = "BIGINT"
	} else if d == database.DialectSQLite {
		rolePK = "INTEGER PRIMARY KEY AUTOINCREMENT"
		roleTS = "TEXT NOT NULL DEFAULT (datetime('now'))"
		soft = "TEXT"
		bigint = "INTEGER"
	}
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS "roles" (
  id ` + rolePK + `,
  name VARCHAR(64) NOT NULL UNIQUE,
  description VARCHAR(255),
  created_at ` + roleTS + `,
  updated_at ` + roleTS + `,
  deleted_at ` + soft + `)`,
		`CREATE TABLE IF NOT EXISTS "permissions" (
  id ` + rolePK + `,
  name VARCHAR(128) NOT NULL UNIQUE,
  description VARCHAR(255),
  created_at ` + roleTS + `,
  updated_at ` + roleTS + `,
  deleted_at ` + soft + `)`,
		`CREATE TABLE IF NOT EXISTS "role_permissions" (
  role_id ` + bigint + ` NOT NULL,
  permission_id ` + bigint + ` NOT NULL,
  PRIMARY KEY (role_id, permission_id))`,
		`CREATE TABLE IF NOT EXISTS "user_roles" (
  user_id ` + bigint + ` NOT NULL,
  role_id ` + bigint + ` NOT NULL,
  PRIMARY KEY (user_id, role_id))`,
	}
	for _, stmt := range ddl {
		if _, err := db.Raw(ctx, stmt); err != nil {
			return errs.Wrap(err, "internal_error", "rbac: 建表失败")
		}
	}
	return nil
}
