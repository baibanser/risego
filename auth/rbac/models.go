// RBAC 模型（ADR-013 表约定）：roles/permissions 走 orm（单主键 + 软删除）。
package rbac

import (
	"github.com/baibanser/risego/v2/orm"
)

// Role 角色（表 roles；软删除后其授权在查询层排除）。
type Role struct {
	orm.Model
	Name        string `db:"name"`
	Description string `db:"description"`
}

func (Role) TableName() string { return "roles" }

// Permission 权限（表 permissions；name 为 action 格式 "模块.操作"）。
type Permission struct {
	orm.Model
	Name        string `db:"name"`
	Description string `db:"description"`
}

func (Permission) TableName() string { return "permissions" }
